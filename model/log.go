package model

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/types"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/gin-gonic/gin"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func applyExplicitLogTextFilter(tx *gorm.DB, column string, value string) (*gorm.DB, error) {
	if value == "" {
		return tx, nil
	}
	if strings.Contains(value, "%") {
		condition, pattern, err := buildLogLikeCondition(column, value)
		if err != nil {
			return nil, err
		}
		return tx.Where(condition, pattern), nil
	}
	return tx.Where(column+" = ?", value), nil
}

func buildLogLikeCondition(column string, value string) (string, string, error) {
	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		pattern, err := sanitizeClickHouseLikePattern(value)
		if err != nil {
			return "", "", err
		}
		return column + " LIKE ?", pattern, nil
	}

	pattern, err := sanitizeLikePattern(value)
	if err != nil {
		return "", "", err
	}
	return column + " LIKE ? ESCAPE '!'", pattern, nil
}

func sanitizeClickHouseLikePattern(input string) (string, error) {
	input = strings.ReplaceAll(input, `\`, `\\`)
	input = strings.ReplaceAll(input, `_`, `\_`)

	if err := validateLikePattern(input); err != nil {
		return "", err
	}
	return input, nil
}

type Log struct {
	Id               int    `json:"id" gorm:"index:idx_created_at_id,priority:2;index:idx_user_id_id,priority:2"`
	UserId           int    `json:"user_id" gorm:"index;index:idx_user_id_id,priority:1"`
	CreatedAt        int64  `json:"created_at" gorm:"bigint;index:idx_created_at_id,priority:1;index:idx_created_at_type"`
	Type             int    `json:"type" gorm:"index:idx_created_at_type"`
	Content          string `json:"content"`
	Username         string `json:"username" gorm:"index;index:index_username_model_name,priority:2;default:''"`
	TokenName        string `json:"token_name" gorm:"index;default:''"`
	ModelName        string `json:"model_name" gorm:"index;index:index_username_model_name,priority:1;default:''"`
	Quota            int    `json:"quota" gorm:"default:0"`
	CostQuota        int    `json:"cost_quota,omitempty" gorm:"default:0"`
	PromptTokens     int    `json:"prompt_tokens" gorm:"default:0"`
	CompletionTokens int    `json:"completion_tokens" gorm:"default:0"`
	CacheReadTokens  int    `json:"cache_read_tokens,omitempty"`
	CacheWriteTokens int    `json:"cache_write_tokens,omitempty"`
	UseTime          int    `json:"use_time" gorm:"default:0"`
	IsStream         bool   `json:"is_stream"`
	// Retried marks an error attempt that was not the failure returned to the caller.
	// List queries filter this column and do not read other.
	Retried           bool   `json:"retried,omitempty"`
	ChannelId         int    `json:"channel" gorm:"index"`
	ChannelName       string `json:"channel_name" gorm:"->"`
	TokenId           int    `json:"token_id" gorm:"default:0;index"`
	Group             string `json:"group" gorm:"index"`
	Ip                string `json:"ip" gorm:"index;default:''"`
	RequestId         string `json:"request_id,omitempty" gorm:"type:varchar(64);index:idx_logs_request_id;default:''"`
	UpstreamRequestId string `json:"upstream_request_id,omitempty" gorm:"type:varchar(128);index:idx_logs_upstream_request_id;default:''"`
	Other             string `json:"other,omitempty"`
}

// don't use iota, avoid change log type value
const (
	LogTypeUnknown = 0
	LogTypeTopup   = 1
	LogTypeConsume = 2
	LogTypeManage  = 3
	LogTypeSystem  = 4
	LogTypeError   = 5
	LogTypeRefund  = 6
	LogTypeLogin   = 7
)

func ensureLogRequestId(log *Log) {
	if log != nil && log.RequestId == "" {
		log.RequestId = common.NewRequestId()
	}
}

func createLog(log *Log) error {
	ensureLogRequestId(log)
	return LOG_DB.Create(log).Error
}

func clickHouseLogOrder(prefix string) string {
	return prefix + "created_at desc, " + prefix + "request_id desc"
}

func assignDisplayLogIds(logs []*Log, startIdx int) {
	for i := range logs {
		logs[i].Id = startIdx + i + 1
	}
}

func formatUserLogs(logs []*Log, startIdx int) {
	for i := range logs {
		logs[i].ChannelName = ""
		logs[i].CostQuota = 0
		logs[i].Other = ""
	}
	assignDisplayLogIds(logs, startIdx)
}

func assignLogListColumns(log *Log, other *LogOther) {
	if log == nil || other == nil {
		return
	}
	log.CacheReadTokens = other.CacheReadTokens()
	log.CacheWriteTokens = other.CacheWriteTokens()
	log.Retried = other.Retried()
}

// FormatAdminLogs removes root-only diagnostics while retaining operational
// admin_info. Root callers must not pass their results through this formatter.
func FormatAdminLogs(logs []*Log) {
	for i := range logs {
		logs[i].Other = formatLogOtherJSON(logs[i].Other, logOtherVisibilityAdmin)
	}
}

// FormatRootLogs normalizes legacy metadata into the current scoped shape
// without removing root-only diagnostics.
func FormatRootLogs(logs []*Log) {
	for i := range logs {
		logs[i].Other = formatLogOtherJSON(logs[i].Other, logOtherVisibilityRoot)
	}
}

// LogOtherAdminRetriedKey marks an error log whose attempt was retried.
// User-facing log queries hide rows whose stored other JSON contains the compact true value.
const LogOtherAdminRetriedKey = "retried"

// LogOtherAdminUpstreamBodyKey stores the upstream response captured for an error log.
// An empty string means the failure was read and the response was empty.
const LogOtherAdminUpstreamBodyKey = "upstream_body"

// applyMinUseTime keeps logs whose response time is greater than minUseTime
// seconds. A negative value leaves the query unchanged, so zero still means
// "slower than zero seconds".
func applyMinUseTime(tx *gorm.DB, column string, minUseTime int) *gorm.DB {
	if tx == nil || minUseTime < 0 {
		return tx
	}
	return tx.Where(column+" > ?", minUseTime)
}

func excludeRetriedAttemptLogs(tx *gorm.DB) *gorm.DB {
	if tx == nil {
		return nil
	}
	// ClickHouse stores the flag as UInt8 and adds it with DEFAULT 0.
	// Other databases can leave rows written before the column existed as NULL;
	// those rows stay visible until an offline backfill sets the flag.
	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		return tx.Where("retried = 0")
	}
	return tx.Where("retried = ? OR retried IS NULL", false)
}

func GetLogByTokenId(tokenId int) (logs []*Log, err error) {
	order := "id desc"
	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		order = clickHouseLogOrder("")
	}
	tx := excludeRetriedAttemptLogs(LOG_DB.Model(&Log{}).Where("token_id = ?", tokenId))
	err = tx.Select(logListColumns()).Order(order).Limit(common.MaxRecentItems).Find(&logs).Error
	formatUserLogs(logs, 0)
	return logs, err
}

func RecordLog(userId int, logType int, content string) {
	if logType == LogTypeConsume && !common.LogConsumeEnabled {
		return
	}
	username, _ := GetUsernameById(userId, false)
	log := &Log{
		UserId:    userId,
		Username:  username,
		CreatedAt: common.GetTimestamp(),
		Type:      logType,
		Content:   content,
	}
	err := createLog(log)
	if err != nil {
		common.SysLog("failed to record log: " + err.Error())
	}
}

// RecordLogWithAdminInfo stores operator metadata under other.admin_info and
// an optional, user-visible operation descriptor under other.op for localization.
func RecordLogWithAdminInfo(userId int, logType int, content string, adminInfo *AuditAdminInfo, operation *AuditOperation, request ...*gin.Context) {
	if logType == LogTypeConsume && !common.LogConsumeEnabled {
		return
	}
	username, _ := GetUsernameById(userId, false)
	log := &Log{
		UserId:    userId,
		Username:  username,
		CreatedAt: common.GetTimestamp(),
		Type:      logType,
		Content:   content,
	}
	if logType == LogTypeManage {
		var c *gin.Context
		if len(request) > 0 {
			c = request[0]
		}
		actorRole := 0
		if c != nil {
			actorRole = c.GetInt("role")
		}
		RecordAuditLog(c, AuditLog{UserId: userId, Username: username, ActorRole: actorRole, Category: AuditCategoryOperation, Content: content, Other: AuditOther{AdminInfo: adminInfo, Op: operation}, Success: true})
		return
	}
	if len(request) > 0 && request[0] != nil {
		log.RequestId = request[0].GetString(common.RequestIdKey)
	}
	if adminInfo != nil || operation != nil {
		data, err := common.Marshal(AuditOther{AdminInfo: adminInfo, Op: operation})
		if err != nil {
			common.SysError("failed to encode log admin info: " + err.Error())
			return
		}
		log.Other = string(data)
	}
	if err := createLog(log); err != nil {
		common.SysLog("failed to record log: " + err.Error())
	}
}

// RecordLoginLog writes new login events to the independent audit table.
// username 由调用方传入（登录流程已持有用户对象），避免额外的数据库查询。
// content 为英文兜底文本（用于导出）；action+params 供前端本地化渲染。
// other 包含 login_method、user_agent 等结构化信息。
func RecordLoginLog(userId, actorRole int, username string, content string, ip string, action string, params map[string]any, other AuditOther, request ...*gin.Context) {
	other.Op = &AuditOperation{Action: action, Params: params}
	var c *gin.Context
	if len(request) > 0 {
		c = request[0]
	}
	RecordAuditLog(c, AuditLog{UserId: userId, Username: username, ActorRole: actorRole, Category: AuditCategoryLogin, Action: action, Content: content, Ip: ip, Other: other, Success: true})
}

// RecordOperationAuditLog writes new operation/security events to the audit table.
// logUserId 为日志归属者，管理审计日志应归属实际操作者；目标资源/用户放入
// action params。username 内部按 logUserId 查询。content 为英文兜底文本（供导出使用）。
// action+params 写入 Other.op，供前端本地化渲染（普通用户可见，不含敏感信息）。
// adminInfo 存放操作者身份（写入 Other.admin_info，普通用户查询时剥离）；
// auditInfo 存放路由/方法/结果等中间件兜底信息（写入 Other.audit_info，普通用户查询时剥离）。
func RecordOperationAuditLog(logUserId, actorRole int, content string, ip string, action string, params map[string]any, adminInfo *AuditAdminInfo, auditInfo *AuditRequestInfo, request ...*gin.Context) {
	username, _ := GetUsernameById(logUserId, false)
	other := AuditOther{
		Op:        &AuditOperation{Action: action, Params: params},
		AdminInfo: adminInfo,
		AuditInfo: auditInfo,
	}
	var c *gin.Context
	if len(request) > 0 {
		c = request[0]
	}
	category := AuditCategoryOperation
	if adminInfo == nil {
		category = AuditCategorySecurity
	}
	status, success := 200, true
	if auditInfo != nil {
		status = auditInfo.Status
		success = auditInfo.Success
	}
	RecordAuditLog(c, AuditLog{UserId: logUserId, Username: username, ActorRole: actorRole, Category: category, Action: action, Content: content, Ip: ip, Status: status, Success: success, Other: other})
}

func RecordTopupLog(userId int, content string, callerIp string, paymentMethod string, callbackPaymentMethod string) {
	username, _ := GetUsernameById(userId, false)
	other := NewLogOther()
	other.MergeAdmin(map[string]any{
		"server_ip":               common.GetIp(),
		"node_name":               common.NodeName,
		"caller_ip":               callerIp,
		"payment_method":          paymentMethod,
		"callback_payment_method": callbackPaymentMethod,
		"version":                 common.Version,
	})
	log := &Log{
		UserId:    userId,
		Username:  username,
		CreatedAt: common.GetTimestamp(),
		Type:      LogTypeTopup,
		Content:   content,
		Ip:        callerIp,
		Other:     other.JSONString(),
	}
	err := createLog(log)
	if err != nil {
		common.SysLog("failed to record topup log: " + err.Error())
	}
}

func RecordErrorLog(c *gin.Context, userId int, channelId int, modelName string, tokenName string, content string, tokenId int, useTimeSeconds int,
	isStream bool, group string, other *LogOther, promptTokens int) {
	logger.LogInfo(c, fmt.Sprintf("record error log: userId=%d, channelId=%d, modelName=%s, tokenName=%s, content=%s", userId, channelId, modelName, tokenName, common.LocalLogPreview(content)))
	username := c.GetString("username")
	requestId := c.GetString(common.RequestIdKey)
	upstreamRequestId := c.GetString(common.UpstreamRequestIdKey)
	AttachErrorRequestBody(c, userId, other)
	otherStr := other.JSONString()
	// 判断是否需要记录 IP
	needRecordIp := false
	if settingMap, err := GetUserSetting(userId, false); err == nil {
		if settingMap.RecordIpLog {
			needRecordIp = true
		}
	}
	log := &Log{
		UserId:           userId,
		Username:         username,
		CreatedAt:        common.GetTimestamp(),
		Type:             LogTypeError,
		Content:          content,
		PromptTokens:     promptTokens,
		CompletionTokens: 0,
		TokenName:        tokenName,
		ModelName:        modelName,
		Quota:            0,
		ChannelId:        channelId,
		TokenId:          tokenId,
		UseTime:          useTimeSeconds,
		IsStream:         isStream,
		Group:            group,
		Ip: func() string {
			if needRecordIp {
				return c.ClientIP()
			}
			return ""
		}(),
		RequestId:         requestId,
		UpstreamRequestId: upstreamRequestId,
		Other:             otherStr,
	}
	assignLogListColumns(log, other)
	err := createLog(log)
	if err != nil {
		logger.LogError(c, "failed to record log: "+err.Error())
	}
}

type RecordConsumeLogParams struct {
	ChannelId        int       `json:"channel_id"`
	PromptTokens     int       `json:"prompt_tokens"`
	CompletionTokens int       `json:"completion_tokens"`
	ModelName        string    `json:"model_name"`
	TokenName        string    `json:"token_name"`
	Quota            int       `json:"quota"`
	CostQuota        int       `json:"cost_quota"`
	Content          string    `json:"content"`
	TokenId          int       `json:"token_id"`
	UseTimeSeconds   int       `json:"use_time_seconds"`
	IsStream         bool      `json:"is_stream"`
	Group            string    `json:"group"`
	Other            *LogOther `json:"other"`
}

// statusClientClosedRequest is nginx's client-closed status. A disconnected
// caller is recorded with it and is not treated as an upstream failure.
const statusClientClosedRequest = 499

// applyStreamEndLog turns idle timeouts and client disconnects into error logs.
// Client disconnects are status 499. The handler does not return that status.
func applyStreamEndLog(content string, other *LogOther) (int, string) {
	reason := streamFailureEndReason(other)
	if reason == "" {
		return LogTypeConsume, content
	}
	prefix := "stream ended: reason=" + reason
	if reason == "client_gone" {
		if other != nil {
			other.SetPublic("status_code", statusClientClosedRequest)
		}
		prefix = fmt.Sprintf("status_code=%d, client closed request", statusClientClosedRequest)
	}
	if content == "" {
		return LogTypeError, prefix
	}
	return LogTypeError, prefix + ", " + content
}

// streamFailureEndReason reports timeout and client disconnects, which are
// stored as error logs with the upstream body already attached to other.
func streamFailureEndReason(other *LogOther) string {
	if other == nil || other.public == nil {
		return ""
	}
	raw, ok := other.public["stream_status"]
	if !ok {
		return ""
	}
	info, ok := raw.(map[string]any)
	if !ok {
		return ""
	}
	reason, _ := info["end_reason"].(string)
	switch reason {
	case "timeout", "client_gone":
		return reason
	default:
		return ""
	}
}

func RecordConsumeLog(c *gin.Context, userId int, params RecordConsumeLogParams) {
	if !common.LogConsumeEnabled {
		return
	}
	logType, content := applyStreamEndLog(params.Content, params.Other)
	logger.LogInfo(c, fmt.Sprintf("record consume log: userId=%d, params=%s", userId, common.GetJsonString(params)))
	if logType == LogTypeError {
		AttachErrorRequestBody(c, userId, params.Other)
	}
	username := c.GetString("username")
	requestId := c.GetString(common.RequestIdKey)
	upstreamRequestId := c.GetString(common.UpstreamRequestIdKey)
	createdAt := common.GetTimestamp()
	otherStr := params.Other.JSONString()
	// 判断是否需要记录 IP
	needRecordIp := false
	if settingMap, err := GetUserSetting(userId, false); err == nil {
		if settingMap.RecordIpLog {
			needRecordIp = true
		}
	}
	log := &Log{
		UserId:           userId,
		Username:         username,
		CreatedAt:        createdAt,
		Type:             logType,
		Content:          content,
		PromptTokens:     params.PromptTokens,
		CompletionTokens: params.CompletionTokens,
		TokenName:        params.TokenName,
		ModelName:        params.ModelName,
		Quota:            params.Quota,
		CostQuota:        params.CostQuota,
		ChannelId:        params.ChannelId,
		TokenId:          params.TokenId,
		UseTime:          params.UseTimeSeconds,
		IsStream:         params.IsStream,
		Group:            params.Group,
		Ip: func() string {
			if needRecordIp {
				return c.ClientIP()
			}
			return ""
		}(),
		RequestId:         requestId,
		UpstreamRequestId: upstreamRequestId,
		Other:             otherStr,
	}
	assignLogListColumns(log, params.Other)
	err := createLog(log)
	if err != nil {
		logger.LogError(c, "failed to record log: "+err.Error())
	}
	if common.DataExportEnabled {
		LogQuotaData(QuotaDataLogParams{
			UserID:    userId,
			Username:  username,
			ModelName: params.ModelName,
			Quota:     params.Quota,
			CostQuota: params.CostQuota,
			CreatedAt: createdAt,
			TokenUsed: params.PromptTokens + params.CompletionTokens,
			UseGroup:  params.Group,
			TokenID:   params.TokenId,
			ChannelID: params.ChannelId,
			NodeName:  common.NodeName,
		})
	}
}

type RecordTaskBillingLogParams struct {
	UserId    int
	LogType   int
	Content   string
	ChannelId int
	ModelName string
	Quota     int
	CostQuota int
	TokenId   int
	Group     string
	Other     *LogOther
	NodeName  string // 任务发起节点；为空时回退当前节点
}

func RecordTaskBillingLog(params RecordTaskBillingLogParams) {
	if params.LogType == LogTypeConsume && !common.LogConsumeEnabled {
		return
	}
	username, _ := GetUsernameById(params.UserId, false)
	tokenName := ""
	if params.TokenId > 0 {
		if token, err := GetTokenById(params.TokenId); err == nil {
			tokenName = token.Name
		}
	}
	createdAt := common.GetTimestamp()
	log := &Log{
		UserId:    params.UserId,
		Username:  username,
		CreatedAt: createdAt,
		Type:      params.LogType,
		Content:   params.Content,
		TokenName: tokenName,
		ModelName: params.ModelName,
		Quota:     params.Quota,
		CostQuota: params.CostQuota,
		ChannelId: params.ChannelId,
		TokenId:   params.TokenId,
		Group:     params.Group,
		Other:     params.Other.JSONString(),
	}
	err := createLog(log)
	if err != nil {
		common.SysLog("failed to record task billing log: " + err.Error())
	}
	if params.LogType == LogTypeConsume && common.DataExportEnabled {
		nodeName := params.NodeName
		if nodeName == "" {
			nodeName = common.NodeName
		}
		LogQuotaData(QuotaDataLogParams{
			UserID:    params.UserId,
			Username:  username,
			ModelName: params.ModelName,
			Quota:     params.Quota,
			CostQuota: params.CostQuota,
			CreatedAt: createdAt,
			UseGroup:  params.Group,
			TokenID:   params.TokenId,
			ChannelID: params.ChannelId,
			NodeName:  nodeName,
		})
	}
}

func GetAllLogs(logType int, startTimestamp int64, endTimestamp int64, modelName string, username string, tokenName string, startIdx int, num int, channel int, group string, requestId string, upstreamRequestId string, minUseTime int) (logs []*Log, total int64, err error) {
	requestId = strings.TrimSpace(requestId)
	upstreamRequestId = strings.TrimSpace(upstreamRequestId)
	// An exact request id identifies one request; the page's default time
	// range must not hide it.
	if requestId != "" || upstreamRequestId != "" {
		startTimestamp, endTimestamp = 0, 0
	}
	var tx *gorm.DB
	if logType == LogTypeUnknown {
		tx = LOG_DB
	} else {
		tx = LOG_DB.Where("logs.type = ?", logType)
	}

	if tx, err = applyExplicitLogTextFilter(tx, "logs.model_name", modelName); err != nil {
		return nil, 0, err
	}
	if tx, err = applyExplicitLogTextFilter(tx, "logs.username", username); err != nil {
		return nil, 0, err
	}
	if tokenName != "" {
		tx = tx.Where("logs.token_name = ?", tokenName)
	}
	if requestId != "" {
		tx = tx.Where("logs.request_id = ?", requestId)
	}
	if upstreamRequestId != "" {
		tx = tx.Where("logs.upstream_request_id = ?", upstreamRequestId)
	}
	tx = applyMinUseTime(tx, "logs.use_time", minUseTime)
	if startTimestamp != 0 {
		tx = tx.Where("logs.created_at >= ?", startTimestamp)
	}
	if endTimestamp != 0 {
		tx = tx.Where("logs.created_at <= ?", endTimestamp)
	}
	if channel != 0 {
		tx = tx.Where("logs.channel_id = ?", channel)
	}
	if group != "" {
		tx = tx.Where("logs."+logGroupCol+" = ?", group)
	}
	err = tx.Model(&Log{}).Count(&total).Error
	if err != nil {
		return nil, 0, err
	}
	order := "logs.created_at desc, logs.id desc"
	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		order = clickHouseLogOrder("logs.")
	}
	err = tx.Select(logListColumns()).Order(order).Limit(num).Offset(startIdx).Find(&logs).Error
	if err != nil {
		return nil, 0, err
	}
	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		assignDisplayLogIds(logs, startIdx)
	}

	channelIds := types.NewSet[int]()
	for _, log := range logs {
		if log.ChannelId != 0 {
			channelIds.Add(log.ChannelId)
		}
	}

	if channelIds.Len() > 0 {
		var channels []struct {
			Id   int    `gorm:"column:id"`
			Name string `gorm:"column:name"`
		}
		if common.MemoryCacheEnabled {
			// Cache get channel
			for _, channelId := range channelIds.Items() {
				if cacheChannel, err := CacheGetChannel(channelId); err == nil {
					channels = append(channels, struct {
						Id   int    `gorm:"column:id"`
						Name string `gorm:"column:name"`
					}{
						Id:   channelId,
						Name: cacheChannel.Name,
					})
				}
			}
		} else {
			// Bulk query channels from DB
			if err = DB.Table("channels").Select("id, name").Where("id IN ?", channelIds.Items()).Find(&channels).Error; err != nil {
				return logs, total, err
			}
		}
		channelMap := make(map[int]string, len(channels))
		for _, channel := range channels {
			channelMap[channel.Id] = channel.Name
		}
		for i := range logs {
			logs[i].ChannelName = channelMap[logs[i].ChannelId]
		}
	}

	return logs, total, err
}

const logSearchCountLimit = 10000

func GetUserLogs(userId int, logType int, startTimestamp int64, endTimestamp int64, modelName string, tokenName string, startIdx int, num int, group string, requestId string, upstreamRequestId string, minUseTime int) (logs []*Log, total int64, err error) {
	requestId = strings.TrimSpace(requestId)
	upstreamRequestId = strings.TrimSpace(upstreamRequestId)
	if requestId != "" || upstreamRequestId != "" {
		startTimestamp, endTimestamp = 0, 0
	}
	var tx *gorm.DB
	if logType == LogTypeUnknown {
		tx = LOG_DB.Where("logs.user_id = ?", userId)
	} else {
		tx = LOG_DB.Where("logs.user_id = ? and logs.type = ?", userId, logType)
	}

	if tx, err = applyExplicitLogTextFilter(tx, "logs.model_name", modelName); err != nil {
		return nil, 0, err
	}
	if tokenName != "" {
		tx = tx.Where("logs.token_name = ?", tokenName)
	}
	if requestId != "" {
		tx = tx.Where("logs.request_id = ?", requestId)
	}
	if upstreamRequestId != "" {
		tx = tx.Where("logs.upstream_request_id = ?", upstreamRequestId)
	}
	tx = applyMinUseTime(tx, "logs.use_time", minUseTime)
	if startTimestamp != 0 {
		tx = tx.Where("logs.created_at >= ?", startTimestamp)
	}
	if endTimestamp != 0 {
		tx = tx.Where("logs.created_at <= ?", endTimestamp)
	}
	if group != "" {
		tx = tx.Where("logs."+logGroupCol+" = ?", group)
	}
	tx = excludeRetriedAttemptLogs(tx)
	err = tx.Model(&Log{}).Limit(logSearchCountLimit).Count(&total).Error
	if err != nil {
		common.SysError("failed to count user logs: " + err.Error())
		return nil, 0, errors.New("查询日志失败")
	}
	order := "logs.id desc"
	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		order = clickHouseLogOrder("logs.")
	}
	err = tx.Select(logListColumns()).Order(order).Limit(num).Offset(startIdx).Find(&logs).Error
	if err != nil {
		common.SysError("failed to search user logs: " + err.Error())
		return nil, 0, errors.New("查询日志失败")
	}

	formatUserLogs(logs, startIdx)
	return logs, total, err
}

type Stat struct {
	Quota     int `json:"quota"`
	CostQuota int `json:"cost_quota"`
	Rpm       int `json:"rpm"`
	Tpm       int `json:"tpm"`
}

type ChannelSettlementRow struct {
	ChannelId int `json:"channel" gorm:"column:channel_id"`
	Quota     int `json:"quota"`
	CostQuota int `json:"cost_quota"`
}

func SumUsedQuota(logType int, startTimestamp int64, endTimestamp int64, modelName string, username string, tokenName string, channel int, group string, minUseTime int) (stat Stat, err error) {
	tx := LOG_DB.Table("logs").Select("COALESCE(sum(quota), 0) quota, COALESCE(sum(cost_quota), 0) cost_quota")

	// 为rpm和tpm创建单独的查询
	rpmTpmQuery := LOG_DB.Table("logs").Select("count(*) rpm, COALESCE(sum(prompt_tokens), 0) + COALESCE(sum(completion_tokens), 0) tpm")

	if tx, err = applyExplicitLogTextFilter(tx, "username", username); err != nil {
		return stat, err
	}
	if rpmTpmQuery, err = applyExplicitLogTextFilter(rpmTpmQuery, "username", username); err != nil {
		return stat, err
	}
	if tokenName != "" {
		tx = tx.Where("token_name = ?", tokenName)
		rpmTpmQuery = rpmTpmQuery.Where("token_name = ?", tokenName)
	}
	if startTimestamp != 0 {
		tx = tx.Where("created_at >= ?", startTimestamp)
	}
	if endTimestamp != 0 {
		tx = tx.Where("created_at <= ?", endTimestamp)
	}
	if tx, err = applyExplicitLogTextFilter(tx, "model_name", modelName); err != nil {
		return stat, err
	}
	if rpmTpmQuery, err = applyExplicitLogTextFilter(rpmTpmQuery, "model_name", modelName); err != nil {
		return stat, err
	}
	if channel != 0 {
		tx = tx.Where("channel_id = ?", channel)
		rpmTpmQuery = rpmTpmQuery.Where("channel_id = ?", channel)
	}
	if group != "" {
		tx = tx.Where(logGroupCol+" = ?", group)
		rpmTpmQuery = rpmTpmQuery.Where(logGroupCol+" = ?", group)
	}
	tx = applyMinUseTime(tx, "use_time", minUseTime)
	rpmTpmQuery = applyMinUseTime(rpmTpmQuery, "use_time", minUseTime)

	tx = tx.Where("type = ?", LogTypeConsume)
	rpmTpmQuery = rpmTpmQuery.Where("type = ?", LogTypeConsume)

	// 只统计最近60秒的rpm和tpm
	rpmTpmQuery = rpmTpmQuery.Where("created_at >= ?", time.Now().Add(-60*time.Second).Unix())

	// 执行查询
	if err := tx.Scan(&stat).Error; err != nil {
		common.SysError("failed to query log stat: " + err.Error())
		return stat, errors.New("查询统计数据失败")
	}
	var rateStat struct {
		Rpm int
		Tpm int
	}
	if err := rpmTpmQuery.Scan(&rateStat).Error; err != nil {
		common.SysError("failed to query rpm/tpm stat: " + err.Error())
		return stat, errors.New("查询统计数据失败")
	}
	stat.Rpm = rateStat.Rpm
	stat.Tpm = rateStat.Tpm

	return stat, nil
}

// UserModelRate is the consume-log request and token rate for one user and model
// over the last 60 seconds. RPM counts requests; TPM sums prompt and completion tokens.
type UserModelRate struct {
	UserId    int    `json:"user_id"`
	Username  string `json:"username"`
	ModelName string `json:"model_name"`
	Rpm       int    `json:"rpm"`
	Tpm       int    `json:"tpm"`
}

// SumUserModelRates returns per-user, per-model RPM and TPM from consume logs
// in the last 60 seconds.
func SumUserModelRates() ([]UserModelRate, error) {
	rows := make([]UserModelRate, 0)
	err := LOG_DB.Table("logs").
		Select("user_id, MAX(username) AS username, model_name, COUNT(*) AS rpm, COALESCE(SUM(prompt_tokens), 0) + COALESCE(SUM(completion_tokens), 0) AS tpm").
		Where("type = ?", LogTypeConsume).
		Where("created_at >= ?", time.Now().Add(-60*time.Second).Unix()).
		Group("user_id, model_name").
		Order("user_id ASC, model_name ASC").
		Scan(&rows).Error
	if err != nil {
		common.SysError("failed to query user model rpm/tpm: " + err.Error())
		return nil, errors.New("查询统计数据失败")
	}
	return rows, nil
}

const sourceIPRankLimit = 20

// SourceIPCount is one client IP, how many consume requests it sent, and the
// API key names recorded on those requests. Keys are ordered by their own
// request count, then by name.
type SourceIPCount struct {
	IP    string   `gorm:"column:ip"`
	Count int64    `gorm:"column:request_count"`
	Keys  []string `gorm:"-"`
}

type sourceIPTokenCount struct {
	IP        string `gorm:"column:ip"`
	TokenName string `gorm:"column:token_name"`
	Count     int64  `gorm:"column:request_count"`
}

// ListUserSourceIPCounts returns the busiest client IPs for one user's consume
// logs. Empty IPs are omitted because request IP logging can be disabled.
func ListUserSourceIPCounts(userID int, startTimestamp int64, endTimestamp int64, modelName string, unnamedModel bool) ([]SourceIPCount, error) {
	rows := make([]SourceIPCount, 0)
	tx := LOG_DB.Table("logs").
		Select("ip, COUNT(*) AS request_count").
		Where("user_id = ? AND type = ? AND ip <> ?", userID, LogTypeConsume, "").
		Where("created_at >= ? AND created_at <= ?", startTimestamp, endTimestamp)
	var err error
	if unnamedModel {
		tx = tx.Where("model_name = ?", "")
	} else if tx, err = applyExplicitLogTextFilter(tx, "model_name", modelName); err != nil {
		return nil, err
	}
	err = tx.Group("ip").
		Order("COUNT(*) DESC, ip ASC").
		Limit(sourceIPRankLimit).
		Scan(&rows).Error
	if err != nil {
		common.SysError("failed to query source ip rank: " + err.Error())
		return nil, errors.New("查询来源 IP 失败")
	}
	if len(rows) == 0 {
		return rows, nil
	}
	ips := make([]string, len(rows))
	for i, row := range rows {
		ips[i] = row.IP
		rows[i].Keys = []string{}
	}
	tokenQuery := LOG_DB.Table("logs").
		Select("ip, token_name, COUNT(*) AS request_count").
		Where("user_id = ? AND type = ? AND ip IN ?", userID, LogTypeConsume, ips).
		Where("created_at >= ? AND created_at <= ?", startTimestamp, endTimestamp)
	if unnamedModel {
		tokenQuery = tokenQuery.Where("model_name = ?", "")
	} else if tokenQuery, err = applyExplicitLogTextFilter(tokenQuery, "model_name", modelName); err != nil {
		return nil, err
	}
	tokens := make([]sourceIPTokenCount, 0)
	if err = tokenQuery.Group("ip, token_name").Scan(&tokens).Error; err != nil {
		common.SysError("failed to query source ip keys: " + err.Error())
		return nil, errors.New("查询来源 IP 失败")
	}
	slices.SortFunc(tokens, func(a, b sourceIPTokenCount) int {
		if a.IP != b.IP {
			return cmp.Compare(a.IP, b.IP)
		}
		if a.Count != b.Count {
			return cmp.Compare(b.Count, a.Count)
		}
		return cmp.Compare(a.TokenName, b.TokenName)
	})
	keysByIP := make(map[string][]string, len(rows))
	for _, token := range tokens {
		keysByIP[token.IP] = append(keysByIP[token.IP], token.TokenName)
	}
	for i := range rows {
		if keys := keysByIP[rows[i].IP]; keys != nil {
			rows[i].Keys = keys
		}
	}
	return rows, nil
}

func SumChannelSettlement(startTimestamp int64, endTimestamp int64, modelName string, channel int) (rows []ChannelSettlementRow, err error) {
	tx := LOG_DB.Table("logs").Select("channel_id, COALESCE(sum(quota), 0) quota, COALESCE(sum(cost_quota), 0) cost_quota")
	if startTimestamp != 0 {
		tx = tx.Where("created_at >= ?", startTimestamp)
	}
	if endTimestamp != 0 {
		tx = tx.Where("created_at <= ?", endTimestamp)
	}
	if tx, err = applyExplicitLogTextFilter(tx, "model_name", modelName); err != nil {
		return nil, err
	}
	if channel != 0 {
		tx = tx.Where("channel_id = ?", channel)
	}
	tx = tx.Where("type = ?", LogTypeConsume).Group("channel_id").Order("channel_id")
	if err := tx.Scan(&rows).Error; err != nil {
		common.SysError("failed to query channel settlement: " + err.Error())
		return nil, errors.New("查询渠道结算失败")
	}
	return rows, nil
}

const monthCostControlLimit = 500

// clickHouseCostAggregation disables bucketed GROUP BY. ClickHouse 25.9 writes
// out-of-order aggregation buckets into BlockInfo, and clickhouse-go negotiates
// a protocol revision that cannot read them. The server then fails the query
// with UNKNOWN_BLOCK_INFO_FIELD, for example "Unknown BlockInfo field number: 54".
func clickHouseCostAggregation(tx *gorm.DB) *gorm.DB {
	if tx == nil || !common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		return tx
	}
	settings := clickhouse.Settings{
		"group_by_two_level_threshold":       0,
		"group_by_two_level_threshold_bytes": 0,
	}
	if clickHouseVersionAtLeast(clickHouseServerVersion(), 25, 9) {
		settings["enable_producing_buckets_out_of_order_in_aggregation"] = 0
	}
	ctx := context.Background()
	if tx.Statement != nil && tx.Statement.Context != nil {
		ctx = tx.Statement.Context
	}
	return tx.WithContext(clickhouse.Context(ctx, clickhouse.WithSettings(settings)))
}

// ErrInvalidMonthCostControl is returned when the view, subject, or dimensions
// cannot be queried.
var ErrInvalidMonthCostControl = errors.New("invalid month cost control")

// MonthCostControlQuery aggregates consume logs for one calendar month.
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
	TokenName   string `json:"token_name" gorm:"column:token_name"`
	ModelName   string `json:"model_name" gorm:"column:model_name"`
	UserId      int    `json:"user_id" gorm:"column:user_id"`
	Username    string `json:"username" gorm:"column:username"`
	Quota       int    `json:"quota" gorm:"column:quota"`
	// cost_total avoids the source column name. ClickHouse rewrites an alias
	// that matches a real column, and also rewrites SUM(cost_quota) in ORDER BY
	// back through that alias into SUM(SUM(cost_quota)).
	CostQuota int `json:"cost_quota" gorm:"column:cost_total"`
	Count     int `json:"count" gorm:"column:count"`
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
		"COUNT(*) AS count",
	}
	groups := make([]string, 0, len(dimensions))
	includeChannel := false
	for _, dimension := range dimensions {
		switch dimension {
		case "group":
			selects = append(selects, logGroupCol+" AS group_name")
			groups = append(groups, logGroupCol)
		case "channel":
			selects = append(selects, "channel_id")
			groups = append(groups, "channel_id")
			includeChannel = true
		case "token":
			selects = append(selects, "token_id", "MAX(token_name) AS token_name")
			groups = append(groups, "token_id")
		case "model":
			selects = append(selects, "model_name")
			groups = append(groups, "model_name")
		case "user":
			selects = append(selects, "user_id", "MAX(username) AS username")
			groups = append(groups, "user_id")
		}
	}

	tx := clickHouseCostAggregation(LOG_DB).Table("logs").
		Select(strings.Join(selects, ", ")).
		Where("type = ?", LogTypeConsume).
		Where("created_at >= ? AND created_at <= ?", start.Unix(), end.Unix())
	if query.View == "user" {
		tx = tx.Where("user_id = ?", query.UserID)
	} else {
		tx = tx.Where("channel_id = ?", *query.ChannelID)
	}
	if len(groups) > 0 {
		tx = tx.Clauses(clause.GroupBy{
			Columns: []clause.Column{{
				Name: strings.Join(groups, ", "),
				Raw:  true,
			}},
		})
	}
	var rows []MonthCostRow
	if err := tx.Order("cost_total DESC").Limit(monthCostControlLimit + 1).Scan(&rows).Error; err != nil {
		return nil, false, err
	}
	if len(groups) == 0 && len(rows) == 1 && rows[0].Count == 0 {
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
	err := clickHouseCostAggregation(LOG_DB).Table("logs").
		Select("channel_id, COALESCE(SUM(quota), 0) AS quota, COALESCE(SUM(cost_quota), 0) AS cost_total, COUNT(*) AS count").
		Where("type = ?", LogTypeConsume).
		Where("created_at >= ? AND created_at <= ?", start.Unix(), end.Unix()).
		Clauses(clause.GroupBy{Columns: []clause.Column{{Name: "channel_id", Raw: true}}}).
		Order("cost_total DESC").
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

func SumUsedToken(logType int, startTimestamp int64, endTimestamp int64, modelName string, username string, tokenName string) (token int) {
	tx := LOG_DB.Table("logs").Select("COALESCE(sum(prompt_tokens), 0) + COALESCE(sum(completion_tokens), 0)")
	if username != "" {
		tx = tx.Where("username = ?", username)
	}
	if tokenName != "" {
		tx = tx.Where("token_name = ?", tokenName)
	}
	if startTimestamp != 0 {
		tx = tx.Where("created_at >= ?", startTimestamp)
	}
	if endTimestamp != 0 {
		tx = tx.Where("created_at <= ?", endTimestamp)
	}
	if modelName != "" {
		tx = tx.Where("model_name = ?", modelName)
	}
	tx.Where("type = ?", LogTypeConsume).Scan(&token)
	return token
}

func CountOldLog(ctx context.Context, targetTimestamp int64) (int64, error) {
	var total int64
	if err := LOG_DB.WithContext(ctx).Model(&Log{}).Where("created_at < ?", targetTimestamp).Count(&total).Error; err != nil {
		return 0, err
	}
	return total, nil
}

func DeleteOldLogBatch(ctx context.Context, targetTimestamp int64, limit int) (int64, error) {
	if limit <= 0 {
		limit = 100
	}
	if nil != ctx.Err() {
		return 0, ctx.Err()
	}

	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		// ClickHouse DELETE is a heavy mutation that rewrites data parts, so
		// per-batch mutations would be pathologically slow. Remove all matching
		// rows in a single synchronous mutation regardless of limit; the reported
		// count lets the caller's progress loop complete in one pass.
		total, err := CountOldLog(ctx, targetTimestamp)
		if err != nil {
			return 0, err
		}
		if total == 0 {
			return 0, nil
		}
		if err := LOG_DB.WithContext(ctx).Exec(
			"ALTER TABLE logs DELETE WHERE created_at < ? SETTINGS mutations_sync = 1",
			targetTimestamp,
		).Error; err != nil {
			return 0, err
		}
		return total, nil
	}

	result := LOG_DB.WithContext(ctx).Where("created_at < ?", targetTimestamp).Limit(limit).Delete(&Log{})
	if nil != result.Error {
		return 0, result.Error
	}
	return result.RowsAffected, nil
}
