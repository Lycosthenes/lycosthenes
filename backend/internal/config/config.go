package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

// BackupSourceConfig 描述单个第三方录播备份 UP 主的同步与解析策略
type BackupSourceConfig struct {
	ID               string   `json:"id"`                           // 稳定标识（如 "cyan_rose_sea", "wonderful_archive"）
	MID              int64    `json:"mid"`                          // B站 UP 主 UID
	Name             string   `json:"name"`                         // 展示全名
	ShortName        string   `json:"short_name"`                   // UI 胶囊短名
	Remark           string   `json:"remark"`                       // 游戏场次播放按钮的公开名称
	ListType         int      `json:"list_type"`                    // 1=Space全投稿, 5=Series系列
	BizID            int64    `json:"biz_id"`                       // 默认与 MID 相同
	TitleInclude     string           `json:"title_include"`                // 标题必须包含的关键词（为空表示专号不过滤）
	TitleExclude     []string         `json:"title_exclude,omitempty"`      // 标题排除关键词（如 合集/切片/其他主播）
	TitleRules       TitleRulesConfig `json:"title_rules,omitempty"`        // 标题正则筛选与结构化信息提取规则
	ExcludeSeriesIDs []int64          `json:"exclude_series_ids,omitempty"` // 离线同步时自动跳过的非录播系列 ID
	VariantMode      string   `json:"variant_mode"`                 // "default_danmaku" | "default_clean"
	ParserProfile    string   `json:"parser_profile"`               // "recorder_ymd_hms" | "cn_md_hm"
	Priority         int      `json:"priority"`                     // 同场排序优先级（越小越靠前）
	Archived         bool     `json:"archived"`                     // true=已停更历史归档源，daily-sync / latest 跳过
	ArchivedUntil    string   `json:"archived_until,omitempty"`     // 停更截止日期（YYYY-MM-DD），供前端翻页按需激活
	MinDurationSec   int      `json:"min_duration_sec"`             // 最小有效回放时长（秒）
}

// CursorSettingKey 返回该源在 app_settings 中独立的翻页游标键
func (s BackupSourceConfig) CursorSettingKey() string {
	return fmt.Sprintf("sync_backup_cursor_%d", s.MID)
}

// EffectiveBizID 返回用于 medialist 接口的 biz_id
func (s BackupSourceConfig) EffectiveBizID() int64 {
	if s.BizID > 0 {
		return s.BizID
	}
	return s.MID
}

// EffectiveListType 返回 medialist listType（默认 1 = UP 主空间全投稿）
func (s BackupSourceConfig) EffectiveListType() int {
	if s.ListType > 0 {
		return s.ListType
	}
	return 1
}

// EffectiveMinDuration 返回最小有效录播时长（秒）
func (s BackupSourceConfig) EffectiveMinDuration() int {
	if s.MinDurationSec > 0 {
		return s.MinDurationSec
	}
	return 60
}

// MatchesTitle 判断视频标题是否符合该录播源的收录过滤规则（关键词 + 正则按 AND 生效）
func (s BackupSourceConfig) MatchesTitle(title string) bool {
	if kw := strings.TrimSpace(s.TitleInclude); kw != "" {
		if !strings.Contains(title, kw) {
			return false
		}
	}
	for _, ex := range s.TitleExclude {
		if ex != "" && strings.Contains(title, ex) {
			return false
		}
	}
	return s.TitleRules.Matches(title)
}

// BackupSourcePriorityByMID 返回第三方录播 UP 主的同场展示/对齐默认优先级（越小越靠前，优先以 SourcesConfig.Priority 为准）
func BackupSourcePriorityByMID(_ int64) int {
	return 100
}

// SourcePriority 返回指定第三方录播源在当前配置中的优先级
func (c *Config) SourcePriority(mid int64) int {
	if src := c.FindBackupSourceByMID(mid); src != nil && src.Priority > 0 {
		return src.Priority
	}
	return 100
}

// SourcesConfig 描述可从管理后台热修改的主播官方源与第三方录播源配置
type SourcesConfig struct {
	TargetUPMID        int64                `json:"target_up_mid"`
	TargetUPName       string               `json:"target_up_name"`
	OfficialRemark     string               `json:"official_remark"`
	OfficialSeriesID   int64                `json:"official_series_id"`
	OfficialTitleRules TitleRulesConfig     `json:"official_title_rules,omitempty"`
	BackupSources      []BackupSourceConfig `json:"backup_sources"`
}

// SourcesRuntimeSnapshot 是数据源配置在某一时刻的一致性只读副本，含兼容旧字段的派生值
type SourcesRuntimeSnapshot struct {
	TargetUPMID        int64
	TargetUPName       string
	OfficialRemark     string
	OfficialSeriesID   int64
	OfficialTitleRules TitleRulesConfig
	BackupUPMID        int64
	BackupUPName       string
	BackupTitleFilter  string
	BackupSources      []BackupSourceConfig
}

// MatchesOfficialTitle 判断官方源视频标题是否符合官方标题正则过滤规则。
func (s SourcesRuntimeSnapshot) MatchesOfficialTitle(title string) bool {
	return s.OfficialTitleRules.Matches(title)
}

func cloneBackupSource(src BackupSourceConfig) BackupSourceConfig {
	cp := src
	if len(src.TitleExclude) > 0 {
		cp.TitleExclude = append([]string(nil), src.TitleExclude...)
	}
	if len(src.ExcludeSeriesIDs) > 0 {
		cp.ExcludeSeriesIDs = append([]int64(nil), src.ExcludeSeriesIDs...)
	}
	return cp
}

func cloneBackupSources(in []BackupSourceConfig) []BackupSourceConfig {
	if len(in) == 0 {
		return nil
	}
	out := make([]BackupSourceConfig, len(in))
	for i := range in {
		out[i] = cloneBackupSource(in[i])
	}
	return out
}

type Config struct {
	sourcesMu sync.RWMutex

	Port              string
	AdminPort         string
	AdminBindHost     string
	PublicBaseURL     string
	DatabaseURL       string
	DataDir           string
	SQLitePath        string
	CacheDir          string
	TargetUPMID        int64
	TargetUPName       string
	OfficialRemark     string
	OfficialSeriesID   int64
	OfficialTitleRules TitleRulesConfig
	BackupUPMID        int64
	BackupUPName      string
	BackupTitleFilter string
	BackupSources     []BackupSourceConfig
	BiliCookie        string
	AdminToken        string
	IPHashSalt        string
	PureDataMode      bool
	StaticDistDir     string
	AutoSyncMinutes   int
	InitialSyncCount  int
	AIProvider        string
	AIBaseURL         string
	AIAPIKey          string
	AIModel           string
	AIAutoTag         bool
	AIDailyMaxJobs    int
}

// EffectiveDataDir 返回统一的持久化数据根目录（供 SQLite、covers、unconfirmed_thumbs 共用，便于 Docker 单卷挂载 /data）
func (c *Config) EffectiveDataDir() string {
	if c != nil {
		if d := strings.TrimSpace(c.DataDir); d != "" {
			return d
		}
		if p := strings.TrimSpace(c.SQLitePath); p != "" {
			return filepath.Dir(p)
		}
	}
	return "./data"
}

// ApplySourcesConfig 在运行期将后台热配置的数据源同步应用到内存配置（并发安全）
func (c *Config) ApplySourcesConfig(sc SourcesConfig) {
	if c == nil {
		return
	}
	cloned := cloneBackupSources(sc.BackupSources)
	c.sourcesMu.Lock()
	defer c.sourcesMu.Unlock()

	c.TargetUPMID = sc.TargetUPMID
	c.TargetUPName = strings.TrimSpace(sc.TargetUPName)
	c.OfficialRemark = strings.TrimSpace(sc.OfficialRemark)
	c.OfficialSeriesID = sc.OfficialSeriesID
	c.OfficialTitleRules = sc.OfficialTitleRules.Normalize()
	c.BackupSources = cloned
	if len(cloned) > 0 {
		c.BackupUPMID = cloned[0].MID
		c.BackupUPName = cloned[0].Name
		c.BackupTitleFilter = cloned[0].TitleInclude
	} else {
		c.BackupUPMID = 0
		c.BackupUPName = ""
		c.BackupTitleFilter = ""
	}
}

// SnapshotSourcesConfig 返回当前生效的数据源配置深拷贝快照（并发安全）
func (c *Config) SnapshotSourcesConfig() SourcesConfig {
	if c == nil {
		return SourcesConfig{}
	}
	c.sourcesMu.RLock()
	defer c.sourcesMu.RUnlock()

	return SourcesConfig{
		TargetUPMID:        c.TargetUPMID,
		TargetUPName:       c.TargetUPName,
		OfficialRemark:     c.OfficialRemark,
		OfficialSeriesID:   c.OfficialSeriesID,
		OfficialTitleRules: c.OfficialTitleRules,
		BackupSources:      cloneBackupSources(c.BackupSources),
	}
}

// SnapshotRuntimeSources 返回含兼容字段在内的完整数据源运行时快照（并发安全）
func (c *Config) SnapshotRuntimeSources() SourcesRuntimeSnapshot {
	if c == nil {
		return SourcesRuntimeSnapshot{}
	}
	c.sourcesMu.RLock()
	defer c.sourcesMu.RUnlock()

	cloned := cloneBackupSources(c.BackupSources)
	backupMID := c.BackupUPMID
	backupName := c.BackupUPName
	backupFilter := c.BackupTitleFilter
	if len(cloned) > 0 && backupMID == 0 {
		backupMID = cloned[0].MID
		backupName = cloned[0].Name
		backupFilter = cloned[0].TitleInclude
	}
	return SourcesRuntimeSnapshot{
		TargetUPMID:        c.TargetUPMID,
		TargetUPName:       c.TargetUPName,
		OfficialRemark:     c.OfficialRemark,
		OfficialSeriesID:   c.OfficialSeriesID,
		OfficialTitleRules: c.OfficialTitleRules,
		BackupUPMID:        backupMID,
		BackupUPName:       backupName,
		BackupTitleFilter:  backupFilter,
		BackupSources:      cloned,
	}
}

// TitleRulesForVideo 返回指定视频来源（official 或 third_party + ownerMID）对应的标题正则规则。
func (c *Config) TitleRulesForVideo(sourceType string, ownerMID int64) TitleRulesConfig {
	if c == nil {
		return TitleRulesConfig{}
	}
	c.sourcesMu.RLock()
	defer c.sourcesMu.RUnlock()
	if sourceType == "official" {
		return c.OfficialTitleRules
	}
	if ownerMID > 0 {
		for i := range c.BackupSources {
			if c.BackupSources[i].MID == ownerMID {
				return c.BackupSources[i].TitleRules
			}
		}
	}
	return TitleRulesConfig{}
}

// EffectiveBackupSources 返回当前生效的第三方录播源列表副本（若仅配置了旧版 BackupUPMID 则自动合成一条，并发安全）
func (c *Config) EffectiveBackupSources() []BackupSourceConfig {
	if c == nil {
		return nil
	}
	c.sourcesMu.RLock()
	defer c.sourcesMu.RUnlock()

	if len(c.BackupSources) > 0 {
		return cloneBackupSources(c.BackupSources)
	}
	if c.BackupUPMID > 0 {
		return []BackupSourceConfig{{
			ID:             "primary_backup",
			MID:            c.BackupUPMID,
			Name:           c.BackupUPName,
			ShortName:      c.BackupUPName,
			ListType:       1,
			BizID:          c.BackupUPMID,
			TitleInclude:   c.BackupTitleFilter,
			TitleExclude:   []string{"合集", "切片"},
			VariantMode:    "default_danmaku",
			ParserProfile:  "recorder_ymd_hms",
			Priority:       10,
			MinDurationSec: 60,
		}}
	}
	return nil
}

// TargetUPNameSnapshot 并发安全读取目标主播名称
func (c *Config) TargetUPNameSnapshot() string {
	if c == nil {
		return ""
	}
	c.sourcesMu.RLock()
	defer c.sourcesMu.RUnlock()
	return c.TargetUPName
}

// FindBackupSourceByMID 按 MID 查找第三方录播源并返回独立副本，避免暴露内部切片指针（并发安全）
func (c *Config) FindBackupSourceByMID(mid int64) *BackupSourceConfig {
	if c == nil || mid <= 0 {
		return nil
	}
	c.sourcesMu.RLock()
	defer c.sourcesMu.RUnlock()

	for i := range c.BackupSources {
		if c.BackupSources[i].MID == mid {
			cp := cloneBackupSource(c.BackupSources[i])
			return &cp
		}
	}
	return nil
}

func Load() *Config {
	upMID, _ := strconv.ParseInt(getEnv("TARGET_UP_MID", "0"), 10, 64)
	offSeries, _ := strconv.ParseInt(getEnv("OFFICIAL_SERIES_ID", "0"), 10, 64)
	backupMID, _ := strconv.ParseInt(getEnv("BACKUP_UP_MID", "0"), 10, 64)
	backupName := getEnv("BACKUP_UP_NAME", "")
	backupFilter := getEnv("BACKUP_TITLE_FILTER", "")
	autoSyncMin, _ := strconv.Atoi(getEnv("AUTO_SYNC_MINUTES", "15"))
	initSyncCnt, _ := strconv.Atoi(getEnv("INITIAL_SYNC_COUNT", "15"))
	if initSyncCnt <= 0 {
		initSyncCnt = 15
	}

	var sources []BackupSourceConfig
	if rawJSON := strings.TrimSpace(os.Getenv("BACKUP_SOURCES_JSON")); rawJSON != "" {
		var parsed []BackupSourceConfig
		if err := json.Unmarshal([]byte(rawJSON), &parsed); err == nil {
			for _, src := range parsed {
				if src.MID > 0 {
					sources = append(sources, src)
				}
			}
		}
	} else {
		sources = make([]BackupSourceConfig, 0, 2)
		if backupMID > 0 {
			if backupName == "" {
				backupName = fmt.Sprintf("录播源 %d", backupMID)
			}
			sources = append(sources, BackupSourceConfig{
				ID:             "primary_backup",
				MID:            backupMID,
				Name:           backupName,
				ShortName:      backupName,
				ListType:       1,
				BizID:          backupMID,
				TitleInclude:   backupFilter,
				TitleExclude:   []string{"合集", "切片"},
				VariantMode:    "default_danmaku",
				ParserProfile:  "recorder_ymd_hms",
				Priority:       10,
				Archived:       false,
				MinDurationSec: 60,
			})
		}
		if getEnv("ENABLE_SECOND_BACKUP_UP", "false") != "false" {
			secondMID, _ := strconv.ParseInt(getEnv("SECOND_BACKUP_UP_MID", "0"), 10, 64)
			if secondMID > 0 && secondMID != backupMID {
				secondName := getEnv("SECOND_BACKUP_UP_NAME", fmt.Sprintf("归档录播源 %d", secondMID))
				sources = append(sources, BackupSourceConfig{
					ID:             "secondary_backup",
					MID:            secondMID,
					Name:           secondName,
					ShortName:      secondName,
					ListType:       1,
					BizID:          secondMID,
					TitleInclude:   "",
					TitleExclude:   []string{"合集", "切片"},
					VariantMode:    "default_clean",
					ParserProfile:  "cn_md_hm",
					Priority:       20,
					Archived:       true,
					MinDurationSec: 600,
				})
			}
		}
	}

	dataDir := strings.TrimSpace(os.Getenv("DATA_DIR"))
	sqlitePath := strings.TrimSpace(os.Getenv("SQLITE_PATH"))
	if sqlitePath == "" {
		if dataDir != "" {
			sqlitePath = filepath.Join(dataDir, "biliup_clip.db")
		} else {
			sqlitePath = "./data/dev.db"
		}
	}
	if dataDir == "" {
		dataDir = filepath.Dir(sqlitePath)
	}
	cacheDir := strings.TrimSpace(os.Getenv("CACHE_DIR"))
	if cacheDir == "" {
		cacheDir = filepath.Join(dataDir, "cache")
	}

	aiDailyMaxJobs, _ := strconv.Atoi(getEnv("AI_DAILY_MAX_JOBS", "0"))
	aiProvider := strings.ToLower(strings.TrimSpace(os.Getenv("AI_PROVIDER")))
	aiBaseURL := strings.TrimSpace(os.Getenv("AI_BASE_URL"))
	aiAPIKey := strings.TrimSpace(os.Getenv("AI_API_KEY"))
	aiModel := strings.TrimSpace(os.Getenv("AI_MODEL"))

	// 兼容旧版 Anthropic 环境变量自动推导
	if aiProvider == "" {
		if aiAPIKey != "" || aiBaseURL != "" {
			aiProvider = "openai"
		} else if os.Getenv("ANTHROPIC_API_KEY") != "" || os.Getenv("ANTHROPIC_AUTH_TOKEN") != "" {
			aiProvider = "anthropic"
		}
	}
	if aiProvider == "anthropic" {
		if aiAPIKey == "" {
			aiAPIKey = strings.TrimSpace(os.Getenv("ANTHROPIC_API_KEY"))
		}
		if aiAPIKey == "" {
			aiAPIKey = strings.TrimSpace(os.Getenv("ANTHROPIC_AUTH_TOKEN"))
		}
		if aiBaseURL == "" {
			aiBaseURL = strings.TrimSpace(os.Getenv("ANTHROPIC_BASE_URL"))
		}
	}

	return &Config{
		Port:              getEnv("PORT", "8080"),
		AdminPort:         getEnv("ADMIN_PORT", ""),
		AdminBindHost:     getEnv("ADMIN_BIND_HOST", "127.0.0.1"),
		PublicBaseURL:     strings.TrimRight(strings.TrimSpace(os.Getenv("PUBLIC_BASE_URL")), "/"),
		DatabaseURL:       os.Getenv("DATABASE_URL"),
		DataDir:           dataDir,
		SQLitePath:        sqlitePath,
		CacheDir:          cacheDir,
		TargetUPMID:       upMID,
		TargetUPName:      getEnv("TARGET_UP_NAME", ""),
		OfficialSeriesID:  offSeries,
		BackupUPMID:       backupMID,
		BackupUPName:      backupName,
		BackupTitleFilter: backupFilter,
		BackupSources:     sources,
		BiliCookie:        os.Getenv("BILI_COOKIE"),
		AdminToken:        getEnv("ADMIN_TOKEN", ""),
		IPHashSalt:        getEnv("IP_HASH_SALT", ""),
		PureDataMode:      getEnv("PURE_DATA_MODE", "false") == "true",
		StaticDistDir:     getEnv("STATIC_DIST_DIR", ""),
		AutoSyncMinutes:   autoSyncMin,
		InitialSyncCount:  initSyncCnt,
		AIProvider:        aiProvider,
		AIBaseURL:         aiBaseURL,
		AIAPIKey:          aiAPIKey,
		AIModel:           aiModel,
		AIAutoTag:         getEnv("AI_AUTO_TAG", "false") == "true",
		AIDailyMaxJobs:    aiDailyMaxJobs,
	}
}

func getEnv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
