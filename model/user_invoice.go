package model

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relaykit/dto"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	invoiceTestCreditName = "Test credit"
	InvoiceStatusIssued   = "issued"
	InvoiceStatusVoid     = "void"
)

var (
	// ErrNothingToInvoice means every quota row in the period is already covered.
	ErrNothingToInvoice = errors.New("nothing new to invoice")
	// ErrInvoiceAlreadyVoid means this invoice was voided earlier.
	ErrInvoiceAlreadyVoid = errors.New("invoice already void")
	// ErrInvoiceNotLatest means a later issued invoice still covers this period.
	ErrInvoiceNotLatest = errors.New("only the latest invoice can be voided")
	// ErrInvoiceVoidUnsupported means the reservation cannot be restored safely.
	ErrInvoiceVoidUnsupported = errors.New("invoice cannot be voided")
)

// UserInvoice is one issued statement. Later invoices for the same month
// cover only quota that was not on an earlier invoice. Voiding the latest
// issued invoice releases the quota, adjustments, and test credit it reserved.
type UserInvoice struct {
	Id             int               `json:"id"`
	UserId         int               `json:"user_id" gorm:"uniqueIndex:uk_user_invoice_seq,priority:1"`
	Period         string            `json:"period" gorm:"size:7;uniqueIndex:uk_user_invoice_seq,priority:2"`
	Sequence       int               `json:"sequence" gorm:"uniqueIndex:uk_user_invoice_seq,priority:3"`
	Number         string            `json:"number" gorm:"size:64;uniqueIndex"`
	Quota          int               `json:"quota"`
	Count          int               `json:"count"`
	TokenUsed      int               `json:"token_used"`
	Status         string            `json:"status" gorm:"size:16"`
	VoidedAt       int64             `json:"voided_at"`
	CreatedAt      int64             `json:"created_at"`
	IssuerSnapshot string            `json:"-" gorm:"column:issuer;type:text"`
	BillToSnapshot string            `json:"-" gorm:"column:bill_to;type:text"`
	Items          []UserInvoiceItem `json:"items" gorm:"-"`
	Issuer         dto.InvoiceParty  `json:"issuer" gorm:"-"`
	BillTo         dto.InvoiceParty  `json:"bill_to" gorm:"-"`
}

type UserInvoiceItem struct {
	Id        int    `json:"id"`
	InvoiceId int    `json:"invoice_id" gorm:"index"`
	ModelName string `json:"model_name" gorm:"size:64"`
	Quota     int    `json:"quota"`
	Count     int    `json:"count"`
	TokenUsed int    `json:"token_used"`
}

// UserInvoiceAllocation stores how much of a quota_data row is already invoiced.
// The next invoice bills the difference, including a later increase of the same hour.
type UserInvoiceAllocation struct {
	Id          int `gorm:"primaryKey"`
	UserId      int `gorm:"uniqueIndex:uk_invoice_alloc,priority:1"`
	QuotaDataId int `gorm:"uniqueIndex:uk_invoice_alloc,priority:2"`
	Quota       int
	Count       int
	TokenUsed   int
}

// UserInvoiceAllocationLine is the reservation one invoice took on a quota row.
// Void restores Prev* when HadAllocation is set, and deletes the row otherwise.
type UserInvoiceAllocationLine struct {
	Id            int `gorm:"primaryKey"`
	InvoiceId     int `gorm:"uniqueIndex:uk_invoice_alloc_line,priority:1"`
	QuotaDataId   int `gorm:"uniqueIndex:uk_invoice_alloc_line,priority:2"`
	Quota         int
	Count         int
	TokenUsed     int
	PrevQuota     int
	PrevCount     int
	PrevTokenUsed int
	HadAllocation bool
}

type UserInvoiceHistory struct {
	Invoices    []UserInvoice    `json:"invoices"`
	Uninvoiced  UserInvoiceSlice `json:"uninvoiced"`
	Issuer      dto.InvoiceParty `json:"issuer"`
	BillTo      dto.InvoiceParty `json:"bill_to"`
	BillToReady bool             `json:"bill_to_ready"`
}

type UserInvoiceSlice struct {
	Quota     int               `json:"quota"`
	Count     int               `json:"count"`
	TokenUsed int               `json:"token_used"`
	Items     []UserInvoiceItem `json:"items"`
}

type invoiceDelta struct {
	row       QuotaData
	quota     int
	count     int
	tokenUsed int
}

func formatUserInvoiceNumber(period string, userId int, sequence int) string {
	return fmt.Sprintf("INV-%s-%04d-%02d", period, userId, sequence)
}

// invoiceQuery starts a new statement on db. lockForUpdate returns a session
// GORM will not clone, so a second query would keep quota_data as its table.
// A row lock on that session is applied again to the new statement.
func invoiceQuery(db *gorm.DB) *gorm.DB {
	ctx := context.Background()
	locked := false
	if db != nil && db.Statement != nil {
		if db.Statement.Context != nil {
			ctx = db.Statement.Context
		}
		_, locked = db.Statement.Clauses["FOR"]
	}
	session := db.Session(&gorm.Session{NewDB: true, Context: ctx})
	if locked {
		return session.Clauses(clause.Locking{Strength: "UPDATE"})
	}
	return session
}

func collectInvoiceDeltas(db *gorm.DB, userId int, period string) ([]invoiceDelta, error) {
	start, end, ok := ParseBillPeriod(period)
	if !ok {
		return nil, fmt.Errorf("invalid period")
	}
	var rows []QuotaData
	if err := invoiceQuery(db).Where("user_id = ? AND created_at >= ? AND created_at <= ?", userId, start.Unix(), end.Unix()).
		Find(&rows).Error; err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return []invoiceDelta{}, nil
	}

	ids := make([]int, 0, len(rows))
	for _, row := range rows {
		if row.Id > 0 {
			ids = append(ids, row.Id)
		}
	}
	allocated := map[int]UserInvoiceAllocation{}
	if len(ids) > 0 {
		var existing []UserInvoiceAllocation
		if err := invoiceQuery(db).Where("user_id = ? AND quota_data_id IN ?", userId, ids).Find(&existing).Error; err != nil {
			return nil, err
		}
		for _, item := range existing {
			allocated[item.QuotaDataId] = item
		}
	}

	deltas := make([]invoiceDelta, 0)
	for _, row := range rows {
		prev := allocated[row.Id]
		delta := invoiceDelta{
			row:       row,
			quota:     row.Quota - prev.Quota,
			count:     row.Count - prev.Count,
			tokenUsed: row.TokenUsed - prev.TokenUsed,
		}
		if delta.quota == 0 && delta.count == 0 && delta.tokenUsed == 0 {
			continue
		}
		deltas = append(deltas, delta)
	}
	return deltas, nil
}

func summarizeInvoiceDeltas(deltas []invoiceDelta) UserInvoiceSlice {
	byModel := map[string]*UserInvoiceItem{}
	slice := UserInvoiceSlice{Items: []UserInvoiceItem{}}
	for _, delta := range deltas {
		item := byModel[delta.row.ModelName]
		if item == nil {
			item = &UserInvoiceItem{ModelName: delta.row.ModelName}
			byModel[delta.row.ModelName] = item
		}
		item.Quota += delta.quota
		item.Count += delta.count
		item.TokenUsed += delta.tokenUsed
		slice.Quota += delta.quota
		slice.Count += delta.count
		slice.TokenUsed += delta.tokenUsed
	}
	for _, item := range byModel {
		slice.Items = append(slice.Items, *item)
	}
	slices.SortFunc(slice.Items, func(a, b UserInvoiceItem) int {
		if n := cmp.Compare(b.Quota, a.Quota); n != 0 {
			return n
		}
		return cmp.Compare(a.ModelName, b.ModelName)
	})
	return slice
}

func attachInvoiceItems(db *gorm.DB, invoices []UserInvoice) error {
	if len(invoices) == 0 {
		return nil
	}
	ids := make([]int, 0, len(invoices))
	index := make(map[int]int, len(invoices))
	for i := range invoices {
		invoices[i].Items = []UserInvoiceItem{}
		ids = append(ids, invoices[i].Id)
		index[invoices[i].Id] = i
	}
	var items []UserInvoiceItem
	if err := db.Where("invoice_id IN ?", ids).Order("quota DESC").Find(&items).Error; err != nil {
		return err
	}
	for _, item := range items {
		position, ok := index[item.InvoiceId]
		if !ok {
			continue
		}
		invoices[position].Items = append(invoices[position].Items, item)
	}
	return nil
}

func ListUserInvoices(userId int, period string) (*UserInvoiceHistory, error) {
	if _, _, ok := ParseBillPeriod(period); !ok {
		return nil, fmt.Errorf("invalid period")
	}
	invoices := make([]UserInvoice, 0)
	if err := DB.Where("user_id = ? AND period = ?", userId, period).
		Order("sequence DESC").
		Find(&invoices).Error; err != nil {
		return nil, err
	}
	if err := attachInvoiceItems(DB, invoices); err != nil {
		return nil, err
	}
	for i := range invoices {
		invoices[i].Issuer = decodeInvoiceParty(invoices[i].IssuerSnapshot)
		invoices[i].BillTo = decodeInvoiceParty(invoices[i].BillToSnapshot)
	}
	uninvoiced, _, _, err := previewUninvoiced(DB, userId, period)
	if err != nil {
		return nil, err
	}
	return &UserInvoiceHistory{
		Invoices:   invoices,
		Uninvoiced: uninvoiced,
	}, nil
}

func IssueUserInvoice(userId int, period string, now time.Time, issuer dto.InvoiceParty, billTo dto.InvoiceParty) (*UserInvoice, error) {
	if _, _, ok := ParseBillPeriod(period); !ok {
		return nil, fmt.Errorf("invalid period")
	}
	var issued *UserInvoice
	var credited int
	err := DB.Transaction(func(tx *gorm.DB) error {
		var account User
		accountErr := lockForUpdate(tx).First(&account, userId).Error
		if accountErr != nil && !errors.Is(accountErr, gorm.ErrRecordNotFound) {
			return accountErr
		}
		deltas, adjustments, summary, deduction, err := loadInvoiceCharge(lockForUpdate(tx), userId, period, account.TestQuota)
		if err != nil {
			return err
		}
		if len(deltas) == 0 && len(adjustments) == 0 {
			return ErrNothingToInvoice
		}
		if deduction > 0 {
			if account.Id == 0 {
				return gorm.ErrRecordNotFound
			}
			if int64(account.Quota) > int64(common.MaxWalletQuota)-int64(deduction) {
				return ErrWalletQuotaLimitExceeded
			}
			result := tx.Model(&User{}).Where("id = ? AND test_quota >= ?", userId, deduction).Updates(map[string]any{
				"test_quota": gorm.Expr("test_quota - ?", deduction),
				"quota":      gorm.Expr("quota + ?", deduction),
			})
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected != 1 {
				return ErrMonthAdjustmentBalance
			}
			credited = deduction
		}

		var last UserInvoice
		if err := lockForUpdate(tx).
			Where("user_id = ? AND period = ?", userId, period).
			Order("sequence DESC").
			Limit(1).
			Find(&last).Error; err != nil {
			return err
		}
		sequence := 1
		if last.Id > 0 {
			sequence = last.Sequence + 1
		}
		issuer = issuer.Normalized()
		billTo = billTo.Normalized()
		issuerRaw, err := common.Marshal(issuer)
		if err != nil {
			return err
		}
		billToRaw, err := common.Marshal(billTo)
		if err != nil {
			return err
		}
		invoice := &UserInvoice{
			UserId:         userId,
			Period:         period,
			Sequence:       sequence,
			Number:         formatUserInvoiceNumber(period, userId, sequence),
			Quota:          summary.Quota,
			Count:          summary.Count,
			TokenUsed:      summary.TokenUsed,
			Status:         InvoiceStatusIssued,
			CreatedAt:      now.Unix(),
			IssuerSnapshot: string(issuerRaw),
			BillToSnapshot: string(billToRaw),
			Issuer:         issuer,
			BillTo:         billTo,
		}
		if err := tx.Create(invoice).Error; err != nil {
			return err
		}
		for i := range summary.Items {
			summary.Items[i].InvoiceId = invoice.Id
		}
		if err := tx.Create(&summary.Items).Error; err != nil {
			return err
		}
		lines := make([]UserInvoiceAllocationLine, 0, len(deltas))
		for _, delta := range deltas {
			var current UserInvoiceAllocation
			err := invoiceQuery(tx).Where("user_id = ? AND quota_data_id = ?", userId, delta.row.Id).
				Limit(1).
				Find(&current).Error
			if err != nil {
				return err
			}
			lines = append(lines, UserInvoiceAllocationLine{
				InvoiceId:     invoice.Id,
				QuotaDataId:   delta.row.Id,
				Quota:         delta.quota,
				Count:         delta.count,
				TokenUsed:     delta.tokenUsed,
				PrevQuota:     current.Quota,
				PrevCount:     current.Count,
				PrevTokenUsed: current.TokenUsed,
				HadAllocation: current.Id > 0,
			})
			if current.Id > 0 {
				if err := tx.Model(&UserInvoiceAllocation{}).Where("id = ?", current.Id).
					Updates(map[string]any{
						"quota":      delta.row.Quota,
						"count":      delta.row.Count,
						"token_used": delta.row.TokenUsed,
					}).Error; err != nil {
					return err
				}
				continue
			}
			if err := tx.Create(&UserInvoiceAllocation{
				UserId:      userId,
				QuotaDataId: delta.row.Id,
				Quota:       delta.row.Quota,
				Count:       delta.row.Count,
				TokenUsed:   delta.row.TokenUsed,
			}).Error; err != nil {
				return err
			}
		}
		if len(lines) > 0 {
			if err := tx.Create(&lines).Error; err != nil {
				return err
			}
		}
		invoice.Items = summary.Items
		issued = invoice
		if len(adjustments) > 0 {
			ids := make([]int, 0, len(adjustments))
			for _, row := range adjustments {
				ids = append(ids, row.Id)
			}
			if err := tx.Model(&UserMonthAdjustment{}).Where("id IN ?", ids).Update("invoice_id", invoice.Id).Error; err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if credited > 0 {
		if err := cacheIncrUserQuota(userId, int64(credited)); err != nil {
			common.SysError("failed to sync invoiced test credit to user quota cache: " + err.Error())
		}
	}
	return issued, nil
}

// VoidUserInvoice marks the latest issued invoice void and releases what it reserved.
// An older invoice stays issued until every later one in the same month is void.
func VoidUserInvoice(userId int, invoiceId int, now time.Time) (*UserInvoice, error) {
	if userId <= 0 || invoiceId <= 0 {
		return nil, gorm.ErrRecordNotFound
	}
	var voided *UserInvoice
	var reversed int
	err := DB.Transaction(func(tx *gorm.DB) error {
		var account User
		if err := lockForUpdate(cleanInvoiceTx(tx)).First(&account, userId).Error; err != nil {
			return err
		}
		var invoice UserInvoice
		if err := lockForUpdate(cleanInvoiceTx(tx)).Where("id = ? AND user_id = ?", invoiceId, userId).First(&invoice).Error; err != nil {
			return err
		}
		if invoice.Status == InvoiceStatusVoid {
			return ErrInvoiceAlreadyVoid
		}
		var newer int64
		if err := lockForUpdate(cleanInvoiceTx(tx)).Model(&UserInvoice{}).
			Where("user_id = ? AND period = ? AND sequence > ? AND COALESCE(status, '') <> ?", userId, invoice.Period, invoice.Sequence, InvoiceStatusVoid).
			Count(&newer).Error; err != nil {
			return err
		}
		if newer > 0 {
			return ErrInvoiceNotLatest
		}
		var lines []UserInvoiceAllocationLine
		if err := lockForUpdate(cleanInvoiceTx(tx)).Where("invoice_id = ?", invoice.Id).Find(&lines).Error; err != nil {
			return err
		}
		if err := rollbackInvoiceAllocations(tx, userId, invoice, lines); err != nil {
			return err
		}
		var items []UserInvoiceItem
		if err := lockForUpdate(cleanInvoiceTx(tx)).Where("invoice_id = ?", invoice.Id).Find(&items).Error; err != nil {
			return err
		}
		deduction := 0
		for _, item := range items {
			if item.ModelName == invoiceTestCreditName && item.Quota < 0 {
				deduction += -item.Quota
			}
		}
		if deduction > 0 {
			if int64(account.TestQuota) > int64(common.MaxWalletQuota)-int64(deduction) {
				return ErrWalletQuotaLimitExceeded
			}
			result := cleanInvoiceTx(tx).Model(&User{}).Where("id = ? AND quota >= ?", userId, deduction).Updates(map[string]any{
				"test_quota": gorm.Expr("test_quota + ?", deduction),
				"quota":      gorm.Expr("quota - ?", deduction),
			})
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected != 1 {
				return ErrMonthAdjustmentBalance
			}
			reversed = deduction
		}
		if err := cleanInvoiceTx(tx).Model(&UserMonthAdjustment{}).Where("user_id = ? AND invoice_id = ?", userId, invoice.Id).
			UpdateColumn("invoice_id", 0).Error; err != nil {
			return err
		}
		voidedAt := now.Unix()
		result := cleanInvoiceTx(tx).Model(&UserInvoice{}).
			Where("id = ? AND user_id = ? AND COALESCE(status, '') <> ?", invoice.Id, userId, InvoiceStatusVoid).
			Updates(map[string]any{
				"status":    InvoiceStatusVoid,
				"voided_at": voidedAt,
			})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return ErrInvoiceAlreadyVoid
		}
		invoice.Status = InvoiceStatusVoid
		invoice.VoidedAt = voidedAt
		invoice.Items = items
		invoice.Issuer = decodeInvoiceParty(invoice.IssuerSnapshot)
		invoice.BillTo = decodeInvoiceParty(invoice.BillToSnapshot)
		voided = &invoice
		return nil
	})
	if err != nil {
		return nil, err
	}
	if reversed > 0 {
		if err := cacheIncrUserQuota(userId, -int64(reversed)); err != nil {
			common.SysError("failed to reverse invoiced test credit in user quota cache: " + err.Error())
		}
	}
	return voided, nil
}

func rollbackInvoiceAllocations(tx *gorm.DB, userId int, invoice UserInvoice, lines []UserInvoiceAllocationLine) error {
	if len(lines) > 0 {
		for _, line := range lines {
			expectedQuota := line.PrevQuota + line.Quota
			expectedCount := line.PrevCount + line.Count
			expectedToken := line.PrevTokenUsed + line.TokenUsed
			if line.HadAllocation {
				result := cleanInvoiceTx(tx).Model(&UserInvoiceAllocation{}).
					Where("user_id = ? AND quota_data_id = ? AND quota = ? AND count = ? AND token_used = ?",
						userId, line.QuotaDataId, expectedQuota, expectedCount, expectedToken).
					Select("quota", "count", "token_used").
					Updates(map[string]any{
						"quota":      line.PrevQuota,
						"count":      line.PrevCount,
						"token_used": line.PrevTokenUsed,
					})
				if result.Error != nil {
					return result.Error
				}
				if result.RowsAffected != 1 {
					return ErrInvoiceVoidUnsupported
				}
				continue
			}
			result := cleanInvoiceTx(tx).Where("user_id = ? AND quota_data_id = ? AND quota = ? AND count = ? AND token_used = ?",
				userId, line.QuotaDataId, expectedQuota, expectedCount, expectedToken).
				Delete(&UserInvoiceAllocation{})
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected != 1 {
				return ErrInvoiceVoidUnsupported
			}
		}
		return nil
	}
	if invoice.Status == InvoiceStatusIssued {
		return nil
	}
	var earlier int64
	if err := lockForUpdate(cleanInvoiceTx(tx)).Model(&UserInvoice{}).
		Where("user_id = ? AND period = ? AND sequence < ? AND COALESCE(status, '') <> ?", userId, invoice.Period, invoice.Sequence, InvoiceStatusVoid).
		Count(&earlier).Error; err != nil {
		return err
	}
	if earlier > 0 {
		return ErrInvoiceVoidUnsupported
	}
	start, end, ok := ParseBillPeriod(invoice.Period)
	if !ok {
		return fmt.Errorf("invalid period")
	}
	var dataIDs []int
	if err := lockForUpdate(cleanInvoiceTx(tx)).Model(&QuotaData{}).
		Where("user_id = ? AND created_at >= ? AND created_at <= ?", userId, start.Unix(), end.Unix()).
		Pluck("id", &dataIDs).Error; err != nil {
		return err
	}
	if len(dataIDs) == 0 {
		return nil
	}
	return cleanInvoiceTx(tx).Where("user_id = ? AND quota_data_id IN ?", userId, dataIDs).Delete(&UserInvoiceAllocation{}).Error
}

// cleanInvoiceTx keeps the current transaction and drops the previous statement.
// lockForUpdate leaves its clause on the session it was given, and a later
// write would keep that WHERE and miss rows whose status is still NULL.
func cleanInvoiceTx(tx *gorm.DB) *gorm.DB {
	return tx.Session(&gorm.Session{NewDB: true})
}

func previewUninvoiced(db *gorm.DB, userId int, period string) (UserInvoiceSlice, []UserMonthAdjustment, int, error) {
	var account User
	err := invoiceQuery(db).Select("test_quota").First(&account, userId).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return UserInvoiceSlice{}, nil, 0, err
	}
	deltas, adjustments, summary, deduction, err := loadInvoiceCharge(db, userId, period, account.TestQuota)
	if err != nil {
		return UserInvoiceSlice{}, nil, 0, err
	}
	if len(deltas) == 0 && len(adjustments) == 0 {
		return UserInvoiceSlice{Items: []UserInvoiceItem{}}, nil, 0, nil
	}
	return summary, adjustments, deduction, nil
}

func loadInvoiceCharge(db *gorm.DB, userId int, period string, testQuota int) ([]invoiceDelta, []UserMonthAdjustment, UserInvoiceSlice, int, error) {
	deltas, err := collectInvoiceDeltas(db, userId, period)
	if err != nil {
		return nil, nil, UserInvoiceSlice{}, 0, err
	}
	adjustments, err := listOpenRegularAdjustments(db, userId, period)
	if err != nil {
		return nil, nil, UserInvoiceSlice{}, 0, err
	}
	summary := summarizeInvoiceDeltas(deltas)
	for _, row := range adjustments {
		summary.Quota -= row.Quota
		summary.Items = append(summary.Items, UserInvoiceItem{
			ModelName: adjustmentInvoiceName(row.Note),
			Quota:     -row.Quota,
		})
	}
	deduction := 0
	if summary.Quota > 0 && testQuota > 0 {
		deduction = min(summary.Quota, testQuota)
		summary.Quota -= deduction
		summary.Items = append(summary.Items, UserInvoiceItem{
			ModelName: invoiceTestCreditName,
			Quota:     -deduction,
		})
	}
	return deltas, adjustments, summary, deduction, nil
}

func adjustmentInvoiceName(note string) string {
	note = strings.TrimSpace(note)
	if note == "" {
		return "Adjustment"
	}
	label := "Adjustment: " + note
	runes := []rune(label)
	if len(runes) > 64 {
		return string(runes[:64])
	}
	return label
}

func decodeInvoiceParty(raw string) dto.InvoiceParty {
	if raw == "" {
		return dto.InvoiceParty{}
	}
	var party dto.InvoiceParty
	if err := common.UnmarshalJsonStr(raw, &party); err != nil {
		return dto.InvoiceParty{}
	}
	return party.Normalized()
}
