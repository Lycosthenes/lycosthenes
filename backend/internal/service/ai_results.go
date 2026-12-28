package service

import (
	"errors"
	"sort"

	"biliup-clip/backend/internal/model"
	"gorm.io/gorm"
)

// LatestSuccessfulAIJobs 只选每场最后一次成功结果。即使成功结果为空，也不回退到更早的草稿。
func LatestSuccessfulAIJobs(db *gorm.DB) *gorm.DB {
	return db.Where("id IN (SELECT MAX(id) FROM ai_analysis_jobs WHERE status = ? GROUP BY session_id)", AIJobStatusDone)
}

// VisiblePendingDraft 对工作台、场次列表和协作广场使用相同的待审条件。
func VisiblePendingDraft(d model.AIDraftSegment, intervals []ManualInterval) bool {
	if d.Status != AIDraftStatusPending || d.AdoptedSegmentUUID != "" || d.EndTime <= d.StartTime {
		return false
	}
	_, _, covered, _ := DraftCoveredByManual(d.StartTime, d.EndTime, intervals)
	return !covered
}

type ManualInterval struct {
	Start  float64 `gorm:"column:start_time"`
	End    float64 `gorm:"column:end_time"`
	UUID   string
	GameID uint
}

// DraftCoveredByManual 计算某段 AI 草稿 [start, end] 被同一场次有效人工切片集合覆盖的时长与比例（区间并集去重）。
// 当覆盖率 >= 50% 或未覆盖剩余时长 < 60s 时，视为该时段已由人工完成打标。
func DraftCoveredByManual(start, end float64, segs []ManualInterval) (coveredSec float64, ratio float64, isCovered bool, bestSeg *ManualInterval) {
	dur := end - start
	if dur <= 0 || len(segs) == 0 {
		return 0, 0, false, nil
	}
	var clipped []ManualInterval
	var maxSingleOverlap float64
	for i := range segs {
		ovS := segs[i].Start
		if start > ovS {
			ovS = start
		}
		ovE := segs[i].End
		if end < ovE {
			ovE = end
		}
		if ovE > ovS {
			ov := ovE - ovS
			clipped = append(clipped, ManualInterval{Start: ovS, End: ovE})
			if ov > maxSingleOverlap {
				maxSingleOverlap = ov
				cp := segs[i]
				bestSeg = &cp
			}
		}
	}
	if len(clipped) == 0 {
		return 0, 0, false, nil
	}
	sort.Slice(clipped, func(i, j int) bool {
		if clipped[i].Start != clipped[j].Start {
			return clipped[i].Start < clipped[j].Start
		}
		return clipped[i].End < clipped[j].End
	})
	curS, curE := clipped[0].Start, clipped[0].End
	for _, iv := range clipped[1:] {
		if iv.Start <= curE {
			if iv.End > curE {
				curE = iv.End
			}
		} else {
			coveredSec += curE - curS
			curS, curE = iv.Start, iv.End
		}
	}
	coveredSec += curE - curS
	ratio = coveredSec / dur
	uncoveredSec := dur - coveredSec
	isCovered = ratio >= 0.50 || (coveredSec > 0 && uncoveredSec < 60)
	return coveredSec, ratio, isCovered, bestSeg
}

// WorkbenchAIJob 的 ID、状态、进度来自最新任务，DraftJobID 标明草稿所属的成功任务。
// 它只用于展示，写回时必须加载未经筛选的原始草稿。
type WorkbenchAIJob struct {
	model.AIAnalysisJob
	DraftJobID uint `json:"draft_job_id,omitempty"`
}

func loadManualIntervals(db *gorm.DB, sessionID uint) ([]ManualInterval, error) {
	var intervals []ManualInterval
	err := db.Model(&model.Segment{}).Select("start_time, end_time").
		Where("session_id = ? AND score > ? AND shadow_hidden = ?", sessionID, HideScoreThreshold, false).
		Scan(&intervals).Error
	return intervals, err
}

// draftSource 允许老客户端不传任务 ID。有来源 ID 时，拒绝在用户预览后被新结果替换的操作。
func (a *AIAutoTagService) draftSource(sessionID uint, expected []uint) (*model.AIAnalysisJob, error) {
	var job model.AIAnalysisJob
	err := a.db.Where("session_id = ? AND status = ?", sessionID, AIJobStatusDone).Order("id DESC").First(&job).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	if len(expected) > 0 && expected[0] != 0 && job.ID != expected[0] {
		return nil, ErrDraftChanged
	}
	if err != nil {
		return nil, nil
	}
	if err := a.hydrateJobDrafts(&job); err != nil {
		return nil, err
	}
	return &job, nil
}

func (a *AIAutoTagService) GetWorkbenchAIJob(sessionID uint) (*WorkbenchAIJob, error) {
	latest, err := a.GetLatestJob(sessionID)
	if err != nil || latest == nil {
		return nil, err
	}
	source := latest
	if latest.Status != AIJobStatusDone {
		source, err = a.draftSource(sessionID, nil)
		if err != nil {
			return nil, err
		}
		// 两次查询之间可能已经有新结果提交。
		if source != nil && source.ID >= latest.ID {
			latest = source
		}
	}
	view := &WorkbenchAIJob{AIAnalysisJob: *latest}
	view.DraftsJSON = ""
	view.Drafts = []model.AIDraftSegment{}
	if source == nil {
		return view, nil
	}
	view.DraftJobID = source.ID
	if len(source.Drafts) == 0 {
		return view, nil
	}
	intervals, err := loadManualIntervals(a.db, sessionID)
	if err != nil {
		return nil, err
	}
	for _, d := range source.Drafts {
		if VisiblePendingDraft(d, intervals) {
			view.Drafts = append(view.Drafts, d)
		}
	}
	return view, nil
}

// saveCurrentDrafts 除了检查草稿原值，还在同一条更新中确认其仍是最近的成功版本。
// 游戏合并、撤销历史认领等明确针对历史任务的维护操作继续用 SaveJobDrafts。
func saveCurrentDrafts(db *gorm.DB, job *model.AIAnalysisJob) error {
	if job.Status != AIJobStatusDone {
		return ErrDraftChanged
	}
	return SaveJobDrafts(db.Where("id = (SELECT MAX(id) FROM ai_analysis_jobs WHERE session_id = ? AND status = ?)", job.SessionID, AIJobStatusDone), job)
}
