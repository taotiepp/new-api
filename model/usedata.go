package model

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

// QuotaData 柱状图数据
type QuotaData struct {
	Id        int    `json:"id"`
	UserID    int    `json:"user_id" gorm:"index"`
	Username  string `json:"username" gorm:"index:idx_qdt_model_user_name,priority:2;size:64;default:''"`
	ModelName string `json:"model_name" gorm:"index:idx_qdt_model_user_name,priority:1;size:64;default:''"`
	CreatedAt int64  `json:"created_at" gorm:"bigint;index:idx_qdt_created_at,priority:2"`
	UseGroup  string `json:"use_group" gorm:"index;size:64;default:''"`
	TokenID   int    `json:"token_id" gorm:"index;default:0"`
	ChannelID int    `json:"channel_id" gorm:"index;default:0"`
	NodeName  string `json:"node_name" gorm:"index;size:64;default:''"`
	TokenUsed int    `json:"token_used" gorm:"default:0"`
	Count     int    `json:"count" gorm:"default:0"`
	Quota     int    `json:"quota" gorm:"default:0"`
	// CostQuota is the channel cost. User-facing responses omit it.
	CostQuota int `json:"cost_quota,omitempty" gorm:"default:0"`
}

// KeyQuotaUsage is one user's usage for a selected time range, split by API key and model.
// TokenName is filled only for keys that still belong to that user.
type KeyQuotaUsage struct {
	TokenID   int    `json:"token_id" gorm:"column:token_id"`
	TokenName string `json:"token_name" gorm:"-"`
	ModelName string `json:"model_name" gorm:"column:model_name"`
	TokenUsed int    `json:"token_used" gorm:"column:token_used"`
	Count     int    `json:"count" gorm:"column:count"`
	Quota     int    `json:"quota" gorm:"column:quota"`
	CostQuota int    `json:"cost_quota,omitempty" gorm:"column:cost_quota"`
}

type QuotaDataLogParams struct {
	UserID    int
	Username  string
	ModelName string
	Quota     int
	CostQuota int
	CreatedAt int64
	TokenUsed int
	UseGroup  string
	TokenID   int
	ChannelID int
	NodeName  string
}

func UpdateQuotaData() {
	for {
		if common.DataExportEnabled {
			common.SysLog("正在更新数据看板数据...")
			SaveQuotaDataCache()
		}
		time.Sleep(time.Duration(common.DataExportInterval) * time.Minute)
	}
}

var CacheQuotaData = make(map[string]*QuotaData)
var CacheQuotaDataLock = sync.Mutex{}

func logQuotaDataCache(quotaData *QuotaData) {
	key := fmt.Sprintf("%d\x00%s\x00%s\x00%d\x00%s\x00%d\x00%d\x00%s",
		quotaData.UserID,
		quotaData.Username,
		quotaData.ModelName,
		quotaData.CreatedAt,
		quotaData.UseGroup,
		quotaData.TokenID,
		quotaData.ChannelID,
		quotaData.NodeName,
	)
	count := quotaData.Count
	quota := quotaData.Quota
	costQuota := quotaData.CostQuota
	tokenUsed := quotaData.TokenUsed
	cachedQuotaData, ok := CacheQuotaData[key]
	if ok {
		cachedQuotaData.Count += count
		cachedQuotaData.Quota += quota
		cachedQuotaData.CostQuota += costQuota
		cachedQuotaData.TokenUsed += tokenUsed
		quotaData = cachedQuotaData
	}
	CacheQuotaData[key] = quotaData
}

func LogQuotaData(params QuotaDataLogParams) {
	// 只精确到小时
	createdAt := params.CreatedAt - (params.CreatedAt % 3600)
	quotaData := &QuotaData{
		UserID:    params.UserID,
		Username:  params.Username,
		ModelName: params.ModelName,
		CreatedAt: createdAt,
		UseGroup:  params.UseGroup,
		TokenID:   params.TokenID,
		ChannelID: params.ChannelID,
		NodeName:  params.NodeName,
		Count:     1,
		Quota:     params.Quota,
		CostQuota: params.CostQuota,
		TokenUsed: params.TokenUsed,
	}

	CacheQuotaDataLock.Lock()
	defer CacheQuotaDataLock.Unlock()
	logQuotaDataCache(quotaData)
}

func SaveQuotaDataCache() {
	CacheQuotaDataLock.Lock()
	defer CacheQuotaDataLock.Unlock()
	size := len(CacheQuotaData)
	// 如果缓存中有数据，就保存到数据库中
	// 1. 先查询数据库中是否有数据
	// 2. 如果有数据，就更新数据
	// 3. 如果没有数据，就插入数据
	for _, quotaData := range CacheQuotaData {
		quotaDataDB := &QuotaData{}
		DB.Table("quota_data").
			Where("user_id = ? and username = ? and model_name = ? and created_at = ? and use_group = ? and token_id = ? and channel_id = ? and node_name = ?",
				quotaData.UserID, quotaData.Username, quotaData.ModelName, quotaData.CreatedAt, quotaData.UseGroup, quotaData.TokenID, quotaData.ChannelID, quotaData.NodeName).
			First(quotaDataDB)
		if quotaDataDB.Id > 0 {
			//quotaDataDB.Count += quotaData.Count
			//quotaDataDB.Quota += quotaData.Quota
			//DB.Table("quota_data").Save(quotaDataDB)
			increaseQuotaData(quotaData)
		} else {
			DB.Table("quota_data").Create(quotaData)
		}
	}
	CacheQuotaData = make(map[string]*QuotaData)
	common.SysLog(fmt.Sprintf("保存数据看板数据成功，共保存%d条数据", size))
}

func increaseQuotaData(quotaData *QuotaData) {
	err := DB.Table("quota_data").
		Where("user_id = ? and username = ? and model_name = ? and created_at = ? and use_group = ? and token_id = ? and channel_id = ? and node_name = ?",
			quotaData.UserID, quotaData.Username, quotaData.ModelName, quotaData.CreatedAt, quotaData.UseGroup, quotaData.TokenID, quotaData.ChannelID, quotaData.NodeName).
		Updates(map[string]any{
			"count":      gorm.Expr("count + ?", quotaData.Count),
			"quota":      gorm.Expr("quota + ?", quotaData.Quota),
			"cost_quota": gorm.Expr("cost_quota + ?", quotaData.CostQuota),
			"token_used": gorm.Expr("token_used + ?", quotaData.TokenUsed),
		}).Error
	if err != nil {
		common.SysLog(fmt.Sprintf("increaseQuotaData error: %s", err))
	}
}

func GetQuotaDataByUsername(username string, startTime int64, endTime int64) (quotaData []*QuotaData, err error) {
	var quotaDatas []*QuotaData
	// 从quota_data表中查询数据
	err = DB.Table("quota_data").
		Select("user_id, username, model_name, created_at, sum(count) as count, sum(quota) as quota, sum(token_used) as token_used").
		Where("username = ? and created_at >= ? and created_at <= ?", username, startTime, endTime).
		Group("user_id, username, model_name, created_at").
		Find(&quotaDatas).Error
	return quotaDatas, err
}

func ListUserKeyQuota(userId int, startTime int64, endTime int64) ([]KeyQuotaUsage, error) {
	rows := make([]KeyQuotaUsage, 0)
	err := DB.Table("quota_data").
		Select("token_id, model_name, sum(count) as count, sum(quota) as quota, sum(cost_quota) as cost_quota, sum(token_used) as token_used").
		Where("user_id = ? and created_at >= ? and created_at <= ?", userId, startTime, endTime).
		Group("token_id, model_name").
		Order("quota DESC, token_id ASC").
		Find(&rows).Error
	if err != nil {
		return nil, err
	}

	seen := make(map[int]struct{}, len(rows))
	tokenIDs := make([]int, 0, len(rows))
	for _, row := range rows {
		if row.TokenID <= 0 {
			continue
		}
		if _, ok := seen[row.TokenID]; ok {
			continue
		}
		seen[row.TokenID] = struct{}{}
		tokenIDs = append(tokenIDs, row.TokenID)
	}
	if len(tokenIDs) == 0 {
		return rows, nil
	}

	var tokens []struct {
		Id   int
		Name string
	}
	if err := DB.Model(&Token{}).
		Select("id, name").
		Where("user_id = ? AND id IN ?", userId, tokenIDs).
		Find(&tokens).Error; err != nil {
		return nil, err
	}
	names := make(map[int]string, len(tokens))
	for _, token := range tokens {
		names[token.Id] = token.Name
	}
	for i := range rows {
		rows[i].TokenName = names[rows[i].TokenID]
	}
	return rows, nil
}

func GetQuotaDataByUserId(userId int, startTime int64, endTime int64) (quotaData []*QuotaData, err error) {
	var quotaDatas []*QuotaData
	// 从quota_data表中查询数据
	err = DB.Table("quota_data").
		Select("user_id, username, model_name, created_at, sum(count) as count, sum(quota) as quota, sum(token_used) as token_used").
		Where("user_id = ? and created_at >= ? and created_at <= ?", userId, startTime, endTime).
		Group("user_id, username, model_name, created_at").
		Find(&quotaDatas).Error
	return quotaDatas, err
}

func GetQuotaDataGroupByUser(startTime int64, endTime int64) (quotaData []*QuotaData, err error) {
	var quotaDatas []*QuotaData
	err = DB.Table("quota_data").
		Select("username, created_at, sum(count) as count, sum(quota) as quota, sum(token_used) as token_used").
		Where("created_at >= ? and created_at <= ?", startTime, endTime).
		Group("username, created_at").
		Find(&quotaDatas).Error
	return quotaDatas, err
}

func GetAllQuotaDates(startTime int64, endTime int64, username string) (quotaData []*QuotaData, err error) {
	if username != "" {
		return GetQuotaDataByUsername(username, startTime, endTime)
	}
	var quotaDatas []*QuotaData
	// 从quota_data表中查询数据
	// only select model_name, sum(count) as count, sum(quota) as quota, model_name, created_at from quota_data group by model_name, created_at;
	//err = DB.Table("quota_data").Where("created_at >= ? and created_at <= ?", startTime, endTime).Find(&quotaDatas).Error
	err = DB.Table("quota_data").Select("model_name, sum(count) as count, sum(quota) as quota, sum(token_used) as token_used, created_at").Where("created_at >= ? and created_at <= ?", startTime, endTime).Group("model_name, created_at").Find(&quotaDatas).Error
	return quotaDatas, err
}

const monthCostControlLimit = 500

// ErrInvalidMonthCostControl is returned when the view, subject, or dimensions
// cannot be queried.
var ErrInvalidMonthCostControl = errors.New("invalid month cost control")

// MonthCostControlQuery aggregates quota_data usage for one calendar month.
// View "user" requires UserID and may group by group, channel, token, and model.
// View "channel" requires ChannelID and may group by user and model.
// CostQuota is the channel cost. Quota is the amount billed to the user.
type MonthCostControlQuery struct {
	Period     string
	View       string
	UserID     int
	ChannelID  *int
	Dimensions []string
}

// MonthCostRow is one aggregated cost-control line.
type MonthCostRow struct {
	GroupName   string `json:"group_name" gorm:"column:group_name"`
	ChannelId   int    `json:"channel_id" gorm:"column:channel_id"`
	ChannelName string `json:"channel_name" gorm:"-"`
	TokenId     int    `json:"token_id" gorm:"column:token_id"`
	TokenName   string `json:"token_name" gorm:"-"`
	ModelName   string `json:"model_name" gorm:"column:model_name"`
	UserId      int    `json:"user_id" gorm:"column:user_id"`
	Username    string `json:"username" gorm:"column:username"`
	Quota       int    `json:"quota" gorm:"column:quota"`
	CostQuota   int    `json:"cost_quota" gorm:"column:cost_total"`
	Count       int    `json:"count" gorm:"column:count"`
}

func ListMonthCostControl(query MonthCostControlQuery) ([]MonthCostRow, bool, error) {
	start, end, ok := ParseBillPeriod(query.Period)
	if !ok {
		return nil, false, ErrInvalidMonthCostControl
	}
	dimensions, err := monthCostControlDimensions(query.View, query.Dimensions)
	if err != nil {
		return nil, false, err
	}
	switch query.View {
	case "user":
		if query.UserID <= 0 {
			return nil, false, ErrInvalidMonthCostControl
		}
	case "channel":
		if query.ChannelID == nil || *query.ChannelID < 0 {
			return nil, false, ErrInvalidMonthCostControl
		}
	default:
		return nil, false, ErrInvalidMonthCostControl
	}

	selects := []string{
		"COALESCE(SUM(quota), 0) AS quota",
		"COALESCE(SUM(cost_quota), 0) AS cost_total",
		"COALESCE(SUM(count), 0) AS count",
	}
	groups := make([]string, 0, len(dimensions))
	includeChannel := false
	includeToken := false
	for _, dimension := range dimensions {
		switch dimension {
		case "group":
			selects = append(selects, "use_group AS group_name")
			groups = append(groups, "use_group")
		case "channel":
			selects = append(selects, "channel_id")
			groups = append(groups, "channel_id")
			includeChannel = true
		case "token":
			selects = append(selects, "token_id")
			groups = append(groups, "token_id")
			includeToken = true
		case "model":
			selects = append(selects, "model_name")
			groups = append(groups, "model_name")
		case "user":
			selects = append(selects, "user_id", "MAX(username) AS username")
			groups = append(groups, "user_id")
		}
	}

	tx := DB.Table("quota_data").
		Select(strings.Join(selects, ", ")).
		Where("created_at >= ? AND created_at <= ?", start.Unix(), end.Unix())
	if query.View == "user" {
		tx = tx.Where("user_id = ?", query.UserID)
	} else {
		tx = tx.Where("channel_id = ?", *query.ChannelID)
	}
	if len(groups) > 0 {
		tx = tx.Group(strings.Join(groups, ", "))
	}
	var rows []MonthCostRow
	if err := tx.Order("cost_total DESC, quota DESC").Limit(monthCostControlLimit + 1).Scan(&rows).Error; err != nil {
		return nil, false, err
	}
	if len(groups) == 0 && len(rows) == 1 && rows[0].Count == 0 && rows[0].Quota == 0 && rows[0].CostQuota == 0 {
		rows = nil
	}
	truncated := len(rows) > monthCostControlLimit
	if truncated {
		rows = rows[:monthCostControlLimit]
	}
	if rows == nil {
		rows = []MonthCostRow{}
	}
	if includeChannel {
		fillMonthCostChannelNames(rows)
	}
	if includeToken {
		if err := fillMonthCostTokenNames(query.UserID, rows); err != nil {
			return nil, false, err
		}
	}
	return rows, truncated, nil
}

// ListMonthChannelCosts returns one row per channel for a calendar month.
// CostQuota is the channel cost. Quota is the amount billed to users.
func ListMonthChannelCosts(period string, keyword string) ([]MonthCostRow, bool, error) {
	start, end, ok := ParseBillPeriod(period)
	if !ok {
		return nil, false, ErrInvalidMonthCostControl
	}
	var rows []MonthCostRow
	err := DB.Table("quota_data").
		Select("channel_id, COALESCE(SUM(quota), 0) AS quota, COALESCE(SUM(cost_quota), 0) AS cost_total, COALESCE(SUM(count), 0) AS count").
		Where("created_at >= ? AND created_at <= ?", start.Unix(), end.Unix()).
		Group("channel_id").
		Order("cost_total DESC, quota DESC").
		Limit(monthCostControlLimit + 1).
		Scan(&rows).Error
	if err != nil {
		return nil, false, err
	}
	truncated := len(rows) > monthCostControlLimit
	if truncated {
		rows = rows[:monthCostControlLimit]
	}
	if rows == nil {
		rows = []MonthCostRow{}
	}
	fillMonthCostChannelNames(rows)
	needle := strings.ToLower(strings.TrimSpace(keyword))
	if needle == "" {
		return rows, truncated, nil
	}
	matched := make([]MonthCostRow, 0, len(rows))
	for _, row := range rows {
		if strings.Contains(strings.ToLower(row.ChannelName), needle) || strings.Contains(strconv.Itoa(row.ChannelId), needle) {
			matched = append(matched, row)
		}
	}
	return matched, truncated, nil
}

func fillMonthCostChannelNames(rows []MonthCostRow) {
	names := make(map[int]string, len(rows))
	for i := range rows {
		id := rows[i].ChannelId
		name, seen := names[id]
		if !seen {
			channel, lookupErr := CacheGetChannel(id)
			if lookupErr == nil && channel != nil {
				name = channel.Name
			}
			names[id] = name
		}
		rows[i].ChannelName = name
	}
}

func fillMonthCostTokenNames(userID int, rows []MonthCostRow) error {
	seen := make(map[int]struct{}, len(rows))
	tokenIDs := make([]int, 0, len(rows))
	for _, row := range rows {
		if row.TokenId <= 0 {
			continue
		}
		if _, ok := seen[row.TokenId]; ok {
			continue
		}
		seen[row.TokenId] = struct{}{}
		tokenIDs = append(tokenIDs, row.TokenId)
	}
	if len(tokenIDs) == 0 {
		return nil
	}
	var tokens []struct {
		Id   int
		Name string
	}
	if err := DB.Unscoped().Model(&Token{}).
		Select("id, name").
		Where("user_id = ? AND id IN ?", userID, tokenIDs).
		Find(&tokens).Error; err != nil {
		return err
	}
	names := make(map[int]string, len(tokens))
	for _, token := range tokens {
		names[token.Id] = token.Name
	}
	for i := range rows {
		rows[i].TokenName = names[rows[i].TokenId]
	}
	return nil
}

func monthCostControlDimensions(view string, requested []string) ([]string, error) {
	var allowed []string
	switch view {
	case "user":
		allowed = []string{"group", "channel", "token", "model"}
	case "channel":
		allowed = []string{"user", "model"}
	default:
		return nil, ErrInvalidMonthCostControl
	}
	seen := make(map[string]struct{}, len(requested))
	dimensions := make([]string, 0, len(requested))
	for _, name := range requested {
		if !slices.Contains(allowed, name) {
			return nil, ErrInvalidMonthCostControl
		}
		if _, ok := seen[name]; ok {
			continue
		}
		seen[name] = struct{}{}
		dimensions = append(dimensions, name)
	}
	return dimensions, nil
}
