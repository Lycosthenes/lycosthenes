package model

import (
	"time"

	"gorm.io/gorm"
)

// VideoSourceType 区分官方回放与第三方野生录播
const (
	SourceOfficial   = "official"
	SourceThirdParty = "third_party"
)

// VideoVariant 区分版本形态（针对 Cyan_Rose_Sea 的双流备份特征：纯净流 vs 弹幕SC内压 vs 官方原流）
const (
	VariantOfficial = "official"
	VariantDanmaku  = "danmaku"
	VariantClean    = "clean"
)

// VideoSyncStatus 区分单视频分P连载状态（第三方约每30分钟追更1P，静默封口后停刷，人工锁定后免动）
const (
	VideoSyncUpdating = "updating" // 连载更新中：定时复查分P与时长增长
	VideoSyncSettled  = "settled"  // 已封口稳态：停止自动轮询
	VideoSyncLocked   = "locked"   // 人工锁定：完全跳过自动轮询与状态改写
)

// HistoricalOfficialStartDate 官方账号 13046 最早直播回放归档日期；早于此日期的仅第三方录播属于「历史录播归档」而非异常缺源
const HistoricalOfficialStartDate = "2021-09-02"

// SessionCompletenessStatus 场次级完整度（区分「更新中/待官方」「历史归档」与「确实缺源/时长异常」）
const (
	SessionCompletenessLiveUpdating      = "live_updating"
	SessionCompletenessWaitingOfficial   = "waiting_official"
	SessionCompletenessComplete          = "complete"
	SessionCompletenessHistoricalArchive = "historical_archive"
	SessionCompletenessMissingOfficial   = "missing_official"
	SessionCompletenessMissingThirdParty = "missing_third_party"
	SessionCompletenessDurationMismatch  = "duration_mismatch"
)

// GameType 区分 Steam 游戏、非 Steam 游戏、直播常规环节（杂谈/休息等）
const (
	GameTypeSteam    = "steam"
	GameTypeNonSteam = "non_steam"
	GameTypeCategory = "category"
)

// GameSubKind 区分隶属于父游戏的子项目形态（如 Minecraft 整合包、LOL 衍生模式/大型赛事）
const (
	CatalogMinecraft = "minecraft"
	SubKindModpack   = "modpack"  // 整合包
	SubKindMod       = "mod"      // 单独模组
	SubKindMinigame  = "minigame" // 小游戏
	SubKindSpinoff   = "spinoff"  // 同宇宙衍生模式（如 LOL 下的云顶之弈）
	SubKindEvent     = "event"    // 跨多场大型活动/杯赛（如 朋友圈杯）
)

// AppSetting 本地轻量配置持久化表（用于保存 B站登录 Cookie、同步游标等，重启不丢失）
type AppSetting struct {
	Key       string    `gorm:"column:key;primaryKey;size:128" json:"key"`
	Value     string    `gorm:"column:value;type:text" json:"value"`
	UpdatedAt time.Time `json:"updated_at"`
}

// SessionGameChip 录播场次列表卡片上展示的精简游戏标签（避免嵌套完整 Game 结构体膨胀体积）
type SessionGameChip struct {
	HeaderImage string `json:"header_image,omitempty"`
	ID          uint   `json:"id"`
	Name        string `json:"name"`
	Color       string `json:"color,omitempty"`
}

// StreamSession 代表一场真实的直播场次
// 可同时挂载「主播官方回放」与「一个或多个第三方录播」，也支持「没有官方回放、仅有第三方录播」的场次
type StreamSession struct {
	ID                   uint              `gorm:"column:id;primaryKey" json:"id"`
	StreamDate           string            `gorm:"column:stream_date;index;size:16;not null" json:"stream_date"` // YYYY-MM-DD
	Title                string            `gorm:"column:title;size:512;not null" json:"title"`
	CompletenessOverride string            `gorm:"column:completeness_override;size:32;default:''" json:"completeness_override,omitempty"` // ""(auto) | complete | missing_official | force_updating
	CompletenessNote     string            `gorm:"column:completeness_note;size:256;default:''" json:"completeness_note,omitempty"`
	Videos               []Video           `gorm:"foreignKey:SessionID" json:"videos,omitempty"`
	HasOfficial          bool              `gorm:"-" json:"has_official"`
	HasThirdParty        bool              `gorm:"-" json:"has_third_party"`
	MaxDuration          int               `gorm:"-" json:"max_duration"`
	SegmentCnt           int64             `gorm:"-" json:"segment_count"`
	AIDraftCount         int               `gorm:"-" json:"ai_draft_count,omitempty"`
	AIJobStatus          string            `gorm:"-" json:"ai_job_status,omitempty"`
	CompletenessStatus   string            `gorm:"-" json:"completeness_status"`
	CompletenessDetail   string            `gorm:"-" json:"completeness_detail,omitempty"`
	Games                []SessionGameChip `gorm:"-" json:"games,omitempty"`
	CreatedAt            time.Time         `json:"created_at"`
	UpdatedAt            time.Time         `json:"updated_at"`

	// 只记录同步时发现的新源、分 P 或时长增长。历史回填及普通复查不触发重分析。
	LastRecordingGrowthAt *time.Time `gorm:"column:last_recording_growth_at;index" json:"-"`
}

// Video 代表挂载在某场直播下的一个 B站 BV 视频源（可能是多P）
// OffsetSec 定义该视频相对于场次基准时间轴的偏移：T_stream = T_video_global + OffsetSec
// 例如：第三方录播比官方晚开录 120 秒，则 OffsetSec = +120；早开录 60 秒，则 OffsetSec = -60
type Video struct {
	ID                 uint        `gorm:"column:id;primaryKey" json:"id"`
	SessionID          uint        `gorm:"column:session_id;index" json:"session_id"`
	BVID               string      `gorm:"column:bvid;uniqueIndex;size:32;not null" json:"bvid"`
	AID                int64       `gorm:"column:aid;index" json:"aid"`
	Title              string      `gorm:"column:title;size:512;not null" json:"title"`
	Cover              string      `gorm:"column:cover;size:1024" json:"cover"`
	Duration           int         `gorm:"column:duration" json:"duration"`
	OffsetSec          float64     `gorm:"column:offset_sec;default:0" json:"offset_sec"`
	PubDate            time.Time   `gorm:"column:pub_date;index" json:"pub_date"`
	StreamDate         string      `gorm:"column:stream_date;index;size:16" json:"stream_date"`
	OwnerMID           int64       `gorm:"column:owner_mid;index" json:"owner_mid"`
	OwnerName          string      `gorm:"column:owner_name;size:128" json:"owner_name"`
	SourceType         string      `gorm:"column:source_type;index;size:32;not null" json:"source_type"`          // official | third_party
	Variant            string      `gorm:"column:variant;size:32;default:'official'" json:"variant"`              // official | danmaku | clean
	SyncStatus         string      `gorm:"column:sync_status;index;size:24;default:'settled'" json:"sync_status"` // updating | settled | locked
	LastPartsChangedAt *time.Time  `gorm:"column:last_parts_changed_at" json:"last_parts_changed_at,omitempty"`
	LastSyncedAt       *time.Time  `gorm:"column:last_synced_at" json:"last_synced_at,omitempty"`
	TitleGames         []string    `gorm:"-" json:"title_games,omitempty"` // 从标题括号自动提取的本场游戏清单
	Parts              []VideoPart `gorm:"foreignKey:VideoID;constraint:OnDelete:CASCADE" json:"parts,omitempty"`
	PartsCount         int         `gorm:"-" json:"parts_count,omitempty"`
	RecordingStart     *time.Time  `gorm:"-" json:"-"` // 分 P 时钟推算的录制起点，供列表清除 Parts 后使用
	SegmentCnt         int64       `gorm:"-" json:"segment_count"`
	CreatedAt          time.Time   `json:"created_at"`
	UpdatedAt          time.Time   `json:"updated_at"`
}

// VideoPart 代表视频下的单个分P（CID 是 B站雪碧图与弹幕/进度条的最小单元）
type VideoPart struct {
	ID        uint   `gorm:"column:id;primaryKey" json:"id"`
	VideoID   uint   `gorm:"column:video_id;index;not null" json:"video_id"`
	BVID      string `gorm:"column:bvid;index;size:32;not null" json:"bvid"`
	CID       int64  `gorm:"column:cid;uniqueIndex;not null" json:"cid"`
	Page      int    `gorm:"column:page" json:"page"`
	PartTitle string `gorm:"column:part_title;size:512" json:"part_title"`
	Duration  int    `gorm:"column:duration" json:"duration"`
	// 按 CID 持久化人工校正，不改写上游页码、标题和时长。0 沿用页码，负数仅从主时间轴排除。
	TimelineOrder   int       `gorm:"column:timeline_order;not null;default:0" json:"-"`
	ClockTitle      string    `gorm:"column:clock_title;not null;default:''" json:"-"`
	StartOffset     int       `gorm:"-" json:"start_offset"`                    // 在本 BV 时间轴上的起始偏移秒数（自动计入断流/休息空隙）
	GapBeforeSec    int       `gorm:"-" json:"gap_before_sec,omitempty"`        // 与上一P结束时间的真实断流/下播休息间隔秒数
	RecordedClock   string    `gorm:"-" json:"recorded_clock,omitempty"`        // 解析出的北京时间 HH:MM:SS（如 17:36:11）
	RoomTitle       string    `gorm:"-" json:"room_title,omitempty"`            // 解析出的当时直播间标题（如 毒匕数值高）
	RoomTitleChange bool      `gorm:"-" json:"room_title_changed,omitempty"`    // 是否在此P发生了直播间改标题（强换游戏信号！）
	VideoshotJSON   string    `gorm:"column:videoshot_json;type:text" json:"-"` // 缓存雪碧图元数据
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
}

// Game 代表标准化的游戏、子整合包或直播环节条目（支持 Steam / Switch / PSV / Xbox / PlayStation / 掌机等多平台与父子两级树结构）
type Game struct {
	LockedFields string       `gorm:"size:256;not null;default:''" json:"locked_fields,omitempty"`
	Sources      []GameSource `gorm:"-" json:"sources,omitempty"`
	Channels     []string     `gorm:"-" json:"channels,omitempty"`
	EntityType   string       `gorm:"-" json:"entity_type,omitempty"`
	CatalogKey   *string      `gorm:"column:catalog_key;uniqueIndex;size:64" json:"catalog_key,omitempty"` // 不随显示名变化的内置目录标识
	ModrinthID   *string      `gorm:"column:modrinth_id;uniqueIndex;size:64" json:"modrinth_id,omitempty"` // 区分大小写的项目 ID
	ID           uint         `gorm:"column:id;primaryKey" json:"id"`
	Type         string       `gorm:"column:type;index;size:32;not null" json:"type"` // steam | non_steam | category
	ParentID     *uint        `gorm:"column:parent_id;index" json:"parent_id,omitempty"`
	Parent       *Game        `gorm:"foreignKey:ParentID" json:"parent,omitempty"`
	SubKind      string       `gorm:"column:sub_kind;size:32" json:"sub_kind,omitempty"`          // modpack | mod | minigame | spinoff | event
	QuickTags    string       `gorm:"column:quick_tags;size:512" json:"quick_tags,omitempty"`     // 逗号分隔的预设快捷玩法模式标签（如 LOL 大乱斗/斗魂竞技场/训练赛）
	Platforms    string       `gorm:"column:platforms;index;size:256" json:"platforms,omitempty"` // 逗号分隔的所属平台标签（如 Steam,Switch,PSV,Xbox,PS5,PS4,PSP,3DS,GBA,PC,手游）
	SteamAppID   *int64       `gorm:"column:steam_app_id;uniqueIndex" json:"steam_appid,omitempty"`
	BangumiID    *int         `gorm:"column:bangumi_id;index" json:"bangumi_id,omitempty"`
	Name         string       `gorm:"column:name;index;size:256;not null" json:"name"`
	NameEN       string       `gorm:"column:name_en;size:256" json:"name_en,omitempty"`
	Aliases      string       `gorm:"column:aliases;size:1024" json:"aliases,omitempty"`
	HeaderImage  string       `gorm:"column:header_image;size:1024" json:"header_image,omitempty"`
	Genres       string       `gorm:"column:genres;size:512" json:"genres,omitempty"`
	ReleaseDate  string       `gorm:"column:release_date;size:64" json:"release_date,omitempty"`
	Color        string       `gorm:"column:color;size:16;default:'#3b82f6'" json:"color"`
	CreatedAt    time.Time    `json:"created_at"`
	UpdatedAt    time.Time    `json:"updated_at"`
}

// Segment 众包打标时间段（锚定在 StreamSession 场次统一时间轴上，天然跨分P & 多源共享）
type Segment struct {
	UUID         string         `gorm:"column:uuid;primaryKey;size:36" json:"uuid"`
	SessionID    uint           `gorm:"column:session_id;index;not null" json:"session_id"`
	BVID         string         `gorm:"column:bvid;index;size:32" json:"bvid"`        // 提交时参考的源 BV 号
	CID          int64          `gorm:"column:cid;index" json:"cid"`                  // 可选：单P提交时的 CID，跨P时为 0
	StartTime    float64        `gorm:"column:start_time;not null" json:"start_time"` // 场次基准时间轴秒数 (T_stream)
	EndTime      float64        `gorm:"column:end_time;not null" json:"end_time"`     // 场次基准时间轴秒数 (T_stream)
	GameID       uint           `gorm:"column:game_id;index;not null" json:"game_id"`
	Game         *Game          `gorm:"foreignKey:GameID" json:"game,omitempty"`
	SubTag       string         `gorm:"column:sub_tag;index;size:64" json:"sub_tag,omitempty"` // 结构化模式/活动快捷标签（如 大乱斗 / 训练赛 / 选人大会）
	Note         string         `gorm:"column:note;size:256" json:"note,omitempty"`
	SubmitterID  string         `gorm:"column:submitter_id;index;size:64;not null" json:"submitter_id"`
	Upvotes      int            `gorm:"column:upvotes;default:1" json:"upvotes"`
	Downvotes    int            `gorm:"column:downvotes;default:0" json:"downvotes"`
	Score        int            `gorm:"column:score;index;default:1" json:"score"`
	Locked       bool           `gorm:"column:locked;default:false" json:"locked"`
	ShadowHidden bool           `gorm:"column:shadow_hidden;default:false" json:"shadow_hidden,omitempty"`
	Adopted      bool           `gorm:"-" json:"adopted"`
	DeletedAt    gorm.DeletedAt `gorm:"column:deleted_at;index" json:"deleted_at,omitempty"`
	CreatedAt    time.Time      `json:"created_at"`
	UpdatedAt    time.Time      `json:"updated_at"`
}

// SegmentVote 记录每个匿名公钥用户对某个片段的投票，带权重与 IP 哈希防多开无痕窗口刷票
type SegmentVote struct {
	ID           uint      `gorm:"column:id;primaryKey" json:"id"`
	SegmentUUID  string    `gorm:"column:segment_uuid;uniqueIndex:idx_seg_user;size:36;not null" json:"segment_uuid"`
	UserID       string    `gorm:"column:user_id;uniqueIndex:idx_seg_user;size:64;not null" json:"user_id"`
	Direction    int       `gorm:"column:direction;not null" json:"direction"` // 1 = 赞, -1 = 踩
	Weight       int       `gorm:"column:weight;default:2" json:"weight"`      // 投票权重：Lv0踩=1, Lv0赞=1, Lv1=2, Lv2=6, Admin=10
	IPHash       string    `gorm:"column:ip_hash;index;size:64" json:"ip_hash,omitempty"`
	ShadowHidden bool      `gorm:"column:shadow_hidden;default:false" json:"shadow_hidden,omitempty"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

// TrustLevel 贡献者信任分级
const (
	TrustNewbie    = 0 // Lv.0 新手沙盒
	TrustRegular   = 1 // Lv.1 常规贡献者
	TrustTrusted   = 2 // Lv.2 认证协作者
	TrustModerator = 3 // Lv.3 观众管理者
	TrustAdmin     = 4 // Lv.4 站长管理员。后台授权仍须单独验证管理端口和凭据。
)

// Contributor 用户信誉、防捣乱状态与跨环境加密漫游凭据
type Contributor struct {
	UserID            string    `gorm:"column:user_id;primaryKey;size:64" json:"user_id"`
	Nickname          string    `gorm:"column:nickname;size:64" json:"nickname,omitempty"`
	TrustLevel        int       `gorm:"column:trust_level;default:0" json:"trust_level"`
	Reputation        int       `gorm:"column:reputation;default:0" json:"reputation"`
	TotalSegments     int       `gorm:"column:total_segments;default:0" json:"total_segments"`
	TotalVotes        int       `gorm:"column:total_votes;default:0" json:"total_votes"`
	Shadowbanned      bool      `gorm:"column:shadowbanned;default:false" json:"shadowbanned"`
	AccountHandleHash string    `gorm:"column:account_handle_hash;index;size:64" json:"-"`
	AccountMasked     string    `gorm:"column:account_masked;size:64" json:"account_masked,omitempty"`
	EncryptedVault    string    `gorm:"column:encrypted_vault;type:text" json:"-"` // AES-256-GCM 加密后的 PrivateUserID，用于跨设备无缝恢复同一身份
	LastIPHash        string    `gorm:"column:last_ip_hash;size:64" json:"last_ip_hash,omitempty"`
	CreatedAt         time.Time `json:"created_at"`
	UpdatedAt         time.Time `json:"updated_at"`
}

// AuditLog 管理员后台操作审计日志
type AuditLog struct {
	ID         uint      `gorm:"column:id;primaryKey" json:"id"`
	ActorID    string    `gorm:"column:actor_id;size:64" json:"actor_id"`
	Action     string    `gorm:"column:action;index;size:64;not null" json:"action"`
	TargetType string    `gorm:"column:target_type;size:32" json:"target_type"`
	TargetID   string    `gorm:"column:target_id;size:64" json:"target_id"`
	Detail     string    `gorm:"column:detail;type:text" json:"detail"`
	CreatedAt  time.Time `json:"created_at"`
}

// AIDraftSegment 单条 AI 识别草稿片段（保存在 AIAnalysisJob.DraftsJSON 中，人工一键采纳后才正式入库为 Segment）
type AIDraftSegment struct {
	ID                  string  `json:"id"`
	StartTime           float64 `json:"start_time"` // 场次统一时间轴秒数 T_stream
	EndTime             float64 `json:"end_time"`
	Kind                string  `json:"kind"` // game | category
	GameName            string  `json:"game_name"`
	Platform            string  `json:"platform,omitempty"`
	SubTag              string  `json:"sub_tag,omitempty"`
	Note                string  `json:"note,omitempty"`
	Confidence          int     `json:"confidence"` // 0 ~ 100
	Evidence            string  `json:"evidence"`
	MatchSource         string  `json:"match_source"` // local | steam | bangumi | modrinth | custom
	MatchedGameID       *uint   `json:"matched_game_id,omitempty"`
	MatchedGame         *Game   `json:"matched_game,omitempty"`
	SuggestedName       string  `json:"suggested_name,omitempty"`
	SuggestedNameEN     string  `json:"suggested_name_en,omitempty"`
	SuggestedSteamAppID *int64  `json:"suggested_steam_appid,omitempty"`
	SuggestedBangumiID  *int    `json:"suggested_bangumi_id,omitempty"`
	SuggestedModrinthID string  `json:"suggested_modrinth_id,omitempty"`
	SuggestedHeaderImg  string  `json:"suggested_header_image,omitempty"`
	SuggestedPlatforms  string  `json:"suggested_platforms,omitempty"`
	SuggestedGenres     string  `json:"suggested_genres,omitempty"`
	SuggestedRelease    string  `json:"suggested_release_date,omitempty"`
	SuggestedParentID   *uint   `json:"suggested_parent_id,omitempty"`
	SuggestedSubKind    string  `json:"suggested_sub_kind,omitempty"`
	Status              string  `json:"status"` // pending | adopted | dismissed
	AdoptedSegmentUUID  string  `json:"adopted_segment_uuid,omitempty"`
}

// AIAnalysisJob 记录每场直播的 AI 视觉分析任务、阶段进度与草稿建议
type AIAnalysisJob struct {
	ID             uint             `gorm:"column:id;primaryKey" json:"id"`
	SessionID      uint             `gorm:"column:session_id;index;not null;uniqueIndex:idx_ai_active_session,where:status = 'queued' OR status = 'running'" json:"session_id"`
	BVID           string           `gorm:"column:bvid;size:32" json:"bvid"`
	Provider       string           `gorm:"column:provider;index;size:32" json:"provider,omitempty"` // openai | anthropic | external
	Status         string           `gorm:"column:status;index;size:24;not null" json:"status"`      // queued | running | done | failed | canceled
	Stage          string           `gorm:"column:stage;size:128" json:"stage"`
	Progress       int              `gorm:"column:progress;default:0" json:"progress"`
	Model          string           `gorm:"column:model;size:128" json:"model"`
	Summary        string           `gorm:"column:summary;type:text" json:"summary"`
	DraftsJSON     string           `gorm:"column:drafts_json;type:text" json:"-"`
	Drafts         []AIDraftSegment `gorm:"-" json:"drafts"`
	FramesAnalyzed int              `gorm:"column:frames_analyzed;default:0" json:"frames_analyzed"`
	SheetsCount    int              `gorm:"column:sheets_count;default:0" json:"sheets_count"`
	InputTokens    int64            `gorm:"column:input_tokens;default:0" json:"input_tokens"`
	OutputTokens   int64            `gorm:"column:output_tokens;default:0" json:"output_tokens"`
	EstimatedCost  float64          `gorm:"column:estimated_cost;default:0" json:"estimated_cost"`
	ErrorKind      string           `gorm:"column:error_kind;index;size:32" json:"error_kind,omitempty"` // quota_exhausted | auth_error | rate_limit | provider_down | budget_blocked | canceled | interrupted | duplicate
	ErrorMsg       string           `gorm:"column:error_msg;type:text" json:"error_msg,omitempty"`
	Trigger        string           `gorm:"column:trigger;index;size:24;default:'manual'" json:"trigger,omitempty"` // manual | auto | batch | retry
	RetryOfJobID   uint             `gorm:"column:retry_of_job_id;index;default:0" json:"retry_of_job_id,omitempty"`
	Attempt        int              `gorm:"column:attempt;default:1" json:"attempt"`
	IgnoreBudget   bool             `gorm:"column:ignore_budget;default:false" json:"ignore_budget,omitempty"`
	StartedAt      *time.Time       `gorm:"column:started_at" json:"started_at,omitempty"`
	FinishedAt     *time.Time       `gorm:"column:finished_at;index" json:"finished_at,omitempty"`
	CreatedAt      time.Time        `gorm:"index" json:"created_at"`
	UpdatedAt      time.Time        `json:"updated_at"`
	WorkerID       string           `gorm:"size:36" json:"-"`
	HeartbeatAt    *time.Time       `json:"-"`
	LeaseUntil     *time.Time       `json:"-"`
}

// SyncTaskRun 记录每一次 B站直播同步、连载分P刷新与对账任务的持久化运行历史，供后台任务中心回溯
type SyncTaskRun struct {
	ID          uint       `gorm:"column:id;primaryKey" json:"id"`
	Kind        string     `gorm:"column:kind;index;size:32;not null" json:"kind"`       // latest | older | catchup_backup | refresh_updating | reconcile_recent | reconcile_full
	Trigger     string     `gorm:"column:trigger;index;size:32;not null" json:"trigger"` // startup | periodic | admin_manual | manual
	Status      string     `gorm:"column:status;index;size:24;not null" json:"status"`   // running | done | failed
	Summary     string     `gorm:"column:summary;type:text" json:"summary"`
	Imported    int        `gorm:"column:imported;default:0" json:"imported"`
	Updated     int        `gorm:"column:updated;default:0" json:"updated"`
	Scanned     int        `gorm:"column:scanned;default:0" json:"scanned"`
	ErrorMsg    string     `gorm:"column:error_msg;type:text" json:"error_msg,omitempty"`
	StartedAt   time.Time  `gorm:"column:started_at;index" json:"started_at"`
	FinishedAt  *time.Time `gorm:"column:finished_at;index" json:"finished_at,omitempty"`
	DurationMs  int64      `gorm:"column:duration_ms;default:0" json:"duration_ms"`
	WorkerID    string     `gorm:"size:36" json:"-"`
	HeartbeatAt *time.Time `json:"-"`
	LeaseUntil  *time.Time `json:"-"`
}

// SystemAlert 系统级运营与额度告警记录（涵盖 AI 预算软预警/熔断、上游欠费/鉴权失效、B站风控等）
type SystemAlert struct {
	ID           uint       `gorm:"column:id;primaryKey" json:"id"`
	DedupKey     string     `gorm:"column:dedup_key;index;size:128" json:"dedup_key,omitempty"`
	Category     string     `gorm:"column:category;index;size:32;not null" json:"category"` // ai_quota | ai_error | bili_risk | sync_error
	Severity     string     `gorm:"column:severity;index;size:16;not null" json:"severity"` // info | warning | critical
	Title        string     `gorm:"column:title;size:256;not null" json:"title"`
	Message      string     `gorm:"column:message;type:text;not null" json:"message"`
	Acknowledged bool       `gorm:"column:acknowledged;index;default:false" json:"acknowledged"`
	NotifiedAt   *time.Time `gorm:"column:notified_at" json:"notified_at,omitempty"`
	CreatedAt    time.Time  `gorm:"index" json:"created_at"`
}

// FeedbackReport 普通观众/贡献者提交的纠错与问题反馈（公网允许查看脱敏公开反馈、提交与同感+1，处理/忽略/回复仅限本机管理后台）
type FeedbackReport struct {
	// 接手与转交仅用于协作管理。对外反馈状态和公开回复不承载内部备注。
	ModeratorID         string     `gorm:"size:64" json:"-"`
	AssignedUntil       *time.Time `json:"-"`
	Escalation          string     `gorm:"type:text" json:"-"`
	ID                  uint       `gorm:"column:id;primaryKey" json:"id"`
	SessionID           uint       `gorm:"column:session_id;index" json:"session_id"`
	GameID              uint       `gorm:"column:game_id;index" json:"game_id,omitempty"`
	BVID                string     `gorm:"column:bvid;index;size:32" json:"bvid"`
	SegmentUUID         string     `gorm:"column:segment_uuid;index;size:64" json:"segment_uuid,omitempty"`
	Category            string     `gorm:"column:category;index;size:32;not null" json:"category"` // too_early | too_late | wrong_end | wrong_game | source_issue | wrong_time | split_session | other
	Message             string     `gorm:"column:message;type:text;not null" json:"message"`
	SubmitterID         string     `gorm:"column:submitter_id;index;size:64" json:"submitter_id"`
	Nickname            string     `gorm:"column:nickname;size:64" json:"nickname,omitempty"`
	IPHash              string     `gorm:"column:ip_hash;size:64" json:"-"`
	AgreeCount          int        `gorm:"column:agree_count;default:0" json:"agree_count"`
	Status              string     `gorm:"column:status;index;size:24;default:'open'" json:"status"` // open | resolved | ignored
	AdminNote           string     `gorm:"column:admin_note;type:text" json:"admin_note,omitempty"`
	ProposedSegmentUUID string     `gorm:"column:proposed_segment_uuid;size:64" json:"proposed_segment_uuid,omitempty"`
	ProposedGameName    string     `gorm:"column:proposed_game_name;size:256" json:"proposed_game_name,omitempty"`
	ProposedBy          string     `gorm:"column:proposed_by;size:64" json:"-"`
	ResolvedBy          string     `gorm:"column:resolved_by;index;size:64" json:"-"`
	CreatedAt           time.Time  `json:"created_at"`
	UpdatedAt           time.Time  `json:"updated_at"`
}

// FeedbackAgreement 记录观众对某条公开纠错反馈的「同感 +1」（唯一索引防止重复刷票）
type FeedbackAgreement struct {
	ID         uint      `gorm:"column:id;primaryKey" json:"id"`
	FeedbackID uint      `gorm:"column:feedback_id;uniqueIndex:idx_fb_agree_uniq;not null" json:"feedback_id"`
	VoterKey   string    `gorm:"column:voter_key;uniqueIndex:idx_fb_agree_uniq;size:96;not null" json:"voter_key"`
	CreatedAt  time.Time `json:"created_at"`
}

// GuestbookMessage 临时公开使用反馈留言区（公网仅允许查看与发布，回复/置顶/隐藏/删除/关闭开关仅限本机管理端口）
type GuestbookMessage struct {
	ID           uint       `gorm:"column:id;primaryKey" json:"id"`
	Category     string     `gorm:"column:category;index;size:32;not null;default:'suggestion'" json:"category"` // bug | suggestion | other
	Content      string     `gorm:"column:content;type:text;not null" json:"content"`
	SubmitterID  string     `gorm:"column:submitter_id;index;size:64" json:"submitter_id"`
	Nickname     string     `gorm:"column:nickname;size:64" json:"nickname,omitempty"`
	DeviceType   string     `gorm:"column:device_type;size:16" json:"device_type,omitempty"` // desktop | mobile
	Pinned       bool       `gorm:"column:pinned;index;default:false" json:"pinned"`
	AdminReply   string     `gorm:"column:admin_reply;type:text" json:"admin_reply,omitempty"`
	AdminReplyAt *time.Time `gorm:"column:admin_reply_at" json:"admin_reply_at,omitempty"`
	Hidden       bool       `gorm:"column:hidden;index;default:false" json:"hidden,omitempty"`
	ShadowHidden bool       `gorm:"column:shadow_hidden;index;default:false" json:"shadow_hidden,omitempty"`
	IPHash       string     `gorm:"column:ip_hash;index;size:64" json:"-"`
	CreatedAt    time.Time  `gorm:"index" json:"created_at"`
	UpdatedAt    time.Time  `json:"updated_at"`
}

// UnconfirmedClaimLog 记录每一次「帮认游戏」众包认领流水，供本机后台审核与一键精准撤回
type UnconfirmedClaimLog struct {
	DraftJobID         uint       `gorm:"column:draft_job_id" json:"draft_job_id,omitempty"`
	ID                 uint       `gorm:"column:id;primaryKey" json:"id"`
	SessionID          uint       `gorm:"column:session_id;index;not null" json:"session_id"`
	DraftID            string     `gorm:"column:draft_id;index;size:64;not null" json:"draft_id"`
	PrevLabel          string     `gorm:"column:prev_label;size:128" json:"prev_label"`
	StartTime          float64    `gorm:"column:start_time" json:"start_time"`
	EndTime            float64    `gorm:"column:end_time" json:"end_time"`
	GameID             uint       `gorm:"column:game_id;index;not null" json:"game_id"`
	GameName           string     `gorm:"column:game_name;size:256" json:"game_name"`
	SubTag             string     `gorm:"column:sub_tag;size:64" json:"sub_tag,omitempty"`
	AdoptedSegmentUUID string     `gorm:"column:adopted_segment_uuid;size:64" json:"adopted_segment_uuid,omitempty"`
	SubmitterID        string     `gorm:"column:submitter_id;index;size:64" json:"submitter_id"`
	Nickname           string     `gorm:"column:nickname;size:64" json:"nickname,omitempty"`
	IPHash             string     `gorm:"column:ip_hash;index;size:64" json:"ip_hash,omitempty"`
	Status             string     `gorm:"column:status;index;size:24;default:'active'" json:"status"` // active | reverted
	RevertedAt         *time.Time `gorm:"column:reverted_at" json:"reverted_at,omitempty"`
	CreatedAt          time.Time  `gorm:"index" json:"created_at"`
}

// GameIDRedirect 记录游戏合并产生的旧 ID -> 新 ID 重定向映射（供离线 vision-tagger 指纹库与外部引用自动对齐）
type GameIDRedirect struct {
	OldGameID uint      `gorm:"column:old_game_id;primaryKey" json:"old_game_id"`
	NewGameID uint      `gorm:"column:new_game_id;index;not null" json:"new_game_id"`
	OldName   string    `gorm:"column:old_name;size:256" json:"old_name,omitempty"`
	MergedAt  time.Time `gorm:"column:merged_at;index" json:"merged_at"`
}

// UIPreferenceStat 记录访客对 UI 视图方案（如游戏时间线：光轨 vs 热力尺）的去重最终偏好（零个人隐私、不存明文 IP）
type UIPreferenceStat struct {
	ID            uint      `gorm:"primaryKey" json:"id"`
	Feature       string    `gorm:"column:feature;size:64;not null;uniqueIndex:idx_ui_pref_feature_client" json:"feature"`
	ClientHash    string    `gorm:"column:client_hash;size:64;not null;uniqueIndex:idx_ui_pref_feature_client" json:"client_hash"`
	InitialChoice string    `gorm:"column:initial_choice;size:32;not null" json:"initial_choice"`
	CurrentChoice string    `gorm:"column:current_choice;size:32;not null;index" json:"current_choice"`
	Device        string    `gorm:"column:device;size:16;not null;index" json:"device"` // desktop | mobile
	SwitchCount   int       `gorm:"column:switch_count;default:0" json:"switch_count"`
	IPHash        string    `gorm:"column:ip_hash;size:64;index" json:"-"`
	CreatedAt     time.Time `gorm:"index" json:"created_at"`
	UpdatedAt     time.Time `gorm:"index" json:"updated_at"`
}

// UnconfirmedRequest 社区发布的「帮认游戏」求助片段（独立于 AIAnalysisJob，防止重跑 AI 覆盖人工求助）
type UnconfirmedRequest struct {
	ID                 uint       `gorm:"column:id;primaryKey" json:"id"`
	DraftID            string     `gorm:"column:draft_id;uniqueIndex;size:64;not null" json:"draft_id"` // 如 "u-a1b2c3d4"
	SessionID          uint       `gorm:"column:session_id;index;not null" json:"session_id"`
	BVID               string     `gorm:"column:bvid;index;size:32" json:"bvid"`
	StartTime          float64    `gorm:"column:start_time;not null" json:"start_time"`
	EndTime            float64    `gorm:"column:end_time;not null" json:"end_time"`
	ClueNote           string     `gorm:"column:clue_note;type:text" json:"clue_note,omitempty"`
	ThumbFile          string     `gorm:"column:thumb_file;size:128" json:"thumb_file,omitempty"`
	SourceKind         string     `gorm:"column:source_kind;size:24;default:'community'" json:"source_kind"` // community | returned
	OriginSegmentUUID  string     `gorm:"column:origin_segment_uuid;size:64" json:"origin_segment_uuid,omitempty"`
	SubmitterID        string     `gorm:"column:submitter_id;index;size:64" json:"submitter_id"`
	Nickname           string     `gorm:"column:nickname;size:64" json:"nickname,omitempty"`
	IPHash             string     `gorm:"column:ip_hash;index;size:64" json:"-"`
	ShadowHidden       bool       `gorm:"column:shadow_hidden;index;default:false" json:"-"`
	Status             string     `gorm:"column:status;index;size:24;default:'open'" json:"status"` // open | claimed | dismissed | covered
	ClaimedGameID      uint       `gorm:"column:claimed_game_id;index" json:"claimed_game_id,omitempty"`
	ClaimedGameName    string     `gorm:"column:claimed_game_name;size:256" json:"claimed_game_name,omitempty"`
	ClaimedSegmentUUID string     `gorm:"column:claimed_segment_uuid;size:64" json:"claimed_segment_uuid,omitempty"`
	ClaimedBy          string     `gorm:"column:claimed_by;index;size:64" json:"claimed_by,omitempty"`
	ClaimedAt          *time.Time `gorm:"column:claimed_at" json:"claimed_at,omitempty"`
	CreatedAt          time.Time  `gorm:"index" json:"created_at"`
	UpdatedAt          time.Time  `json:"updated_at"`
}
