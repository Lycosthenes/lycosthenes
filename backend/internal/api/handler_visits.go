package api

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/v2"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"biliup-clip/backend/internal/model"
	"biliup-clip/backend/internal/observability"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

const visitBodyLimit = 1024

func validEntry(v string) bool {
	switch v {
	case "games", "game_page", "game_modal", "videos", "random", "identify", "report", "guestbook":
		return true
	}
	return false
}

func validAction(v string) bool {
	switch v {
	case "select", "default", "resume", "native_resume", "next":
		return true
	}
	return false
}

func validVariant(v string) bool {
	return v == model.VariantOfficial || v == model.VariantClean || v == model.VariantDanmaku
}

func validDevice(v string) bool { return v == "desktop" || v == "mobile" }

// 每类事件只接受其所需的字段。时间和来源由服务端填写。
func decodeVisit(body []byte) (observability.VisitEvent, bool) {
	var event observability.VisitEvent
	type visitHeader struct {
		EventID   string `json:"event_id"`
		EventKind string `json:"event_kind"`
		Entry     string `json:"entry"`
		Device    string `json:"device"`
		VisitID   string `json:"visit_id"`
	}
	var header visitHeader
	if err := json.Unmarshal(body, &header); err != nil || len(header.EventID) != 36 {
		return event, false
	}
	id, ok := monitorUUID(header.EventID)
	if !ok || (header.Entry != "" && !validEntry(header.Entry)) || (header.Device != "" && !validDevice(header.Device)) {
		return event, false
	}
	event.EventID, event.EventKind = id, header.EventKind
	event.Entry, event.Device = header.Entry, header.Device
	if header.VisitID != "" {
		visit, ok := monitorUUID(header.VisitID)
		if !ok {
			return event, false
		}
		digest := sha256.Sum256([]byte(visit))
		event.VisitKey = hex.EncodeToString(digest[:16])
	}
	event.Client = observability.ClientWeb
	switch event.EventKind {
	case "page_view":
		if header.Entry == "" || header.Entry == "game_modal" || header.Entry == "random" || json.Unmarshal(body, &header, json.RejectUnknownMembers(true)) != nil {
			return event, false
		}
	case "game_open":
		if header.Entry != "" && header.Entry != "game_page" && header.Entry != "game_modal" {
			return event, false
		}
		var game struct {
			visitHeader
			GameID uint32 `json:"game_id"`
		}
		if err := json.Unmarshal(body, &game, json.RejectUnknownMembers(true)); err != nil || game.GameID == 0 {
			return event, false
		}
		event.GameID = uint(game.GameID)
	case "replay_open", "version_select":
		var replay struct {
			visitHeader
			SessionID    uint32 `json:"session_id"`
			Variant      string `json:"variant"`
			OriginGameID uint32 `json:"origin_game_id"`
			Action       string `json:"action"`
			BVID         string `json:"bvid"`
			Part         uint16 `json:"part"`
			StartSec     *int   `json:"start_sec"`
		}
		if err := json.Unmarshal(body, &replay, json.RejectUnknownMembers(true)); err != nil || replay.SessionID == 0 {
			return event, false
		}
		if !validVariant(replay.Variant) || (replay.Action != "" && (!validAction(replay.Action) || (replay.Action == "select") != (event.EventKind == "version_select"))) {
			return event, false
		}
		if replay.BVID != "" && !monitorBVID.MatchString(replay.BVID) || replay.Part > 0 && replay.BVID == "" ||
			replay.StartSec != nil && (replay.Part == 0 || *replay.StartSec < 0 || *replay.StartSec > 86400 || replay.Action == "native_resume") {
			return event, false
		}
		switch event.Entry {
		case "game_modal", "game_page", "random":
			if replay.OriginGameID == 0 {
				return event, false
			}
		case "videos", "identify", "":
			if replay.OriginGameID != 0 {
				return event, false
			}
		default:
			return event, false
		}
		event.SessionID, event.Variant = uint(replay.SessionID), replay.Variant
		event.GameID, event.Action, event.BVID, event.Part, event.StartSec = uint(replay.OriginGameID), replay.Action, replay.BVID, int(replay.Part), replay.StartSec
		if event.EventKind == "version_select" {
			event.Action = "select"
		}
	default:
		return event, false
	}
	return event, true
}

func visitTargetExists(db *gorm.DB, event observability.VisitEvent) (bool, error) {
	var count int64
	if event.EventKind == "page_view" {
		return true, nil
	}
	if event.GameID != 0 {
		err := db.Model(&model.Game{}).Where("id = ?", event.GameID).Count(&count).Error
		if err != nil || count == 0 || event.EventKind == "game_open" {
			return count > 0, err
		}
	}
	source := model.SourceThirdParty
	if event.Variant == model.VariantOfficial {
		source = model.SourceOfficial
	}
	q := db.Model(&model.Video{}).Joins("JOIN stream_sessions s ON s.id = videos.session_id").
		Where("videos.session_id = ? AND videos.source_type = ? AND videos.variant = ?", event.SessionID, source, event.Variant)
	if event.BVID != "" {
		q = q.Where("videos.bvid = ?", event.BVID)
	}
	if event.Part > 0 {
		q = q.Joins("JOIN video_parts p ON p.video_id=videos.id AND p.page=?", event.Part)
		if event.StartSec != nil {
			q = q.Where("(p.duration<=0 OR p.duration>=?)", *event.StartSec)
		}
	}
	err := q.Count(&count).Error
	return count > 0, err
}

func (s *Server) handleReportVisit(c *gin.Context) {
	setPrivateNoStore(c)
	if c.GetHeader("DNT") == "1" || c.GetHeader("Sec-GPC") == "1" {
		c.Status(http.StatusNoContent)
		return
	}
	site := c.GetHeader("Sec-Fetch-Site")
	if requestClient(c) != observability.ClientWeb || (site != "" && site != "same-origin") {
		c.Status(http.StatusForbidden)
		return
	}
	if !s.visitLimiter.allow(s.hashClientIP(c)) {
		c.Status(http.StatusTooManyRequests)
		return
	}
	if contentType, _, err := mime.ParseMediaType(c.GetHeader("Content-Type")); err != nil || contentType != gin.MIMEJSON {
		c.Status(http.StatusUnsupportedMediaType)
		return
	}
	body, err := io.ReadAll(io.LimitReader(c.Request.Body, visitBodyLimit+1))
	if len(body) > visitBodyLimit {
		c.Status(http.StatusRequestEntityTooLarge)
		return
	}
	event, valid := decodeVisit(body)
	if err != nil || !valid {
		c.Status(http.StatusBadRequest)
		return
	}
	ctx := c.Request.Context()
	found, err := visitTargetExists(s.db.WithContext(ctx), event)
	if queryFailed(c, err) {
		return
	}
	if !found {
		c.Status(http.StatusBadRequest)
		return
	}
	event.OccurredMS = time.Now().UnixMilli()
	if !writeFailed(c, observability.AddVisit(ctx, s.db, event)) {
		c.Status(http.StatusNoContent)
	}
}

func (s *Server) handleVisitOverview(c *gin.Context) {
	window, ok := monitorWindow(c.DefaultQuery("range", "24h"))
	if !ok {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的统计时段"})
		return
	}
	stats, err := observability.ReadVisits(c.Request.Context(), s.db, time.Now(), window)
	if !queryFailed(c, err) {
		c.JSON(http.StatusOK, stats)
	}
}

var visitZone = time.FixedZone("UTC+8", 8*3600)

func parseVisitQuery(c *gin.Context, now time.Time, rankings bool) (observability.VisitQuery, bool, bool) {
	var f observability.VisitQuery
	var err error
	f.Limit, err = strconv.Atoi(c.DefaultQuery("limit", "50"))
	if err != nil || f.Limit < 1 || f.Limit > 200 {
		return f, false, false
	}
	f.Offset, err = strconv.Atoi(c.DefaultQuery("offset", "0"))
	if err != nil || f.Offset < 0 || f.Offset > 10000000 {
		return f, false, false
	}
	end := now
	if raw, ok := c.GetQuery("as_of_ms"); ok {
		ms, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || ms <= 0 || ms > now.UnixMilli() {
			return f, false, false
		}
		end = time.UnixMilli(ms)
	}
	f.EndMS = end.UnixMilli()
	interval := c.DefaultQuery("range", "24h")
	if rankings && (interval == "30d" || interval == "90d") {
		days := 30
		if interval == "90d" {
			days = 90
		}
		// 汇总的最小粒度是整日，无法按毫秒截断今日数据。
		f.StartMS = now.In(visitZone).AddDate(0, 0, 1-days).UnixMilli()
		f.EndMS = now.UnixMilli()
		return f, true, true
	}
	window, ok := monitorWindow(interval)
	if !ok {
		return f, false, false
	}
	period := time.Minute
	if window >= 24*time.Hour {
		period = time.Hour
	}
	f.StartMS = end.Truncate(period).Add(period - window).UnixMilli()
	// 会话路径覆盖全部尚在保留期内的事件，包括首个不完整的小时。
	if window == 7*24*time.Hour && c.Query("visit_key") != "" {
		f.StartMS = end.Add(-window).UnixMilli() + 1
	}
	if date := c.Query("date"); date != "" {
		start, err := time.ParseInLocation("2006-01-02", date, visitZone)
		if err != nil {
			return f, false, false
		}
		f.StartMS = start.UnixMilli()
		f.EndMS = min(f.EndMS, start.AddDate(0, 0, 1).UnixMilli()-1)
	}
	f.StartMS = max(f.StartMS, now.Add(-7*24*time.Hour).UnixMilli()+1)
	f.Search = strings.TrimSpace(c.Query("q"))
	if !utf8.ValidString(f.Search) || strings.ContainsRune(f.Search, 0) || utf8.RuneCountInString(f.Search) > 128 {
		return f, false, false
	}
	if id := c.Query("game_id"); id != "" {
		f.GameID = monitorID(id)
		if f.GameID == 0 {
			return f, false, false
		}
	}
	if id := c.Query("session_id"); id != "" {
		f.SessionID = monitorID(id)
		if f.SessionID == 0 {
			return f, false, false
		}
	}
	f.Kind, f.Entry, f.Device, f.Action, f.Variant, f.BVID, f.VisitKey = c.Query("event_kind"), c.Query("entry"), c.Query("device"), c.Query("action"), c.Query("variant"), c.Query("bvid"), c.Query("visit_key")
	switch f.Kind {
	case "", "game_open", "replay_open", "version_select", "page_view":
	default:
		return f, false, false
	}
	if f.VisitKey != "" {
		if len(f.VisitKey) != 32 {
			return f, false, false
		}
		if _, err := hex.DecodeString(f.VisitKey); err != nil {
			return f, false, false
		}
	}
	valid := (f.Entry == "" || validEntry(f.Entry)) && (f.Device == "" || validDevice(f.Device)) && (f.Action == "" || validAction(f.Action)) && (f.Variant == "" || validVariant(f.Variant)) && (f.BVID == "" || monitorBVID.MatchString(f.BVID))
	return f, false, valid
}

func (s *Server) handleVisitDetails(c *gin.Context) {
	now := time.Now()
	ctx := c.Request.Context()
	section := c.Param("section")
	if section == "history" {
		stats, err := observability.ReadVisitHistory(ctx, s.db, now)
		if !queryFailed(c, err) {
			c.JSON(http.StatusOK, stats)
		}
		return
	}
	f, daily, valid := parseVisitQuery(c, now, section == "rankings")
	group := c.DefaultQuery("group", "games")
	if !valid || (group != "games" && group != "sessions" && group != "sources") {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的访问筛选条件"})
		return
	}
	var data any
	var err error
	switch section {
	case "events":
		data, err = observability.ReadVisitEvents(ctx, s.db, f)
	case "paths":
		data, err = observability.ReadVisitPaths(ctx, s.db, f)
	case "rankings":
		data, err = observability.ReadVisitRankings(ctx, s.db, f, group, daily)
	default:
		c.Status(http.StatusNotFound)
		return
	}
	if !queryFailed(c, err) {
		c.JSON(http.StatusOK, data)
	}
}
