package duplicate

import (
	"encoding/json"
	"fmt"
	"html"
	"log"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"

	"gov-research-archive-dedup/backend/internal/config"
	"gov-research-archive-dedup/backend/internal/db"
	"gov-research-archive-dedup/backend/internal/models"
	"gov-research-archive-dedup/backend/internal/services/audit"
	"gov-research-archive-dedup/backend/internal/services/documentparser"
	fingerprintsvc "gov-research-archive-dedup/backend/internal/services/fingerprint"
	"gov-research-archive-dedup/backend/internal/services/parsedstore"
)

const (
	maxLCSMatrixCells       = 250000
	maxHighlightMatrixCells = 250000
	maxReportSegments       = 12
	maxSourceMatchesPerBlock = 3
	minComparableChars      = 25
	longParagraphChars      = 220
	longSentenceChars       = 80
	sentenceWindowChars     = 60
	sentenceWindowStepChars = 20
)

var (
	lineSplitRegexp       = regexp.MustCompile(`[\n\r]+`)
	paragraphBreakRegexp  = regexp.MustCompile(`\n\s*\n+`)
	inlineSplitRegexp     = regexp.MustCompile(`[。！？；;!?：:]`)
	whitespaceRegexp      = regexp.MustCompile(`\s+`)
)

type Service struct {
	DB           *db.Client
	Settings     config.Settings
	AuditService *audit.Service

	queue chan string
	once  sync.Once
}

func New(database *db.Client, settings config.Settings, auditService *audit.Service) *Service {
	return &Service{
		DB:           database,
		Settings:     settings,
		AuditService: auditService,
		queue:        make(chan string, 64),
	}
}

func (s *Service) Enqueue(taskID string) {
	s.once.Do(func() {
		go s.workerLoop()
	})
	log.Printf("[duplicate] enqueue task_id=%s", taskID)
	s.queue <- taskID
}

func (s *Service) GetTask(taskID string) (models.DuplicateTaskRead, bool, error) {
	return s.getTask(taskID)
}

func (s *Service) ResumeIncompleteTasks() error {
	var rows []struct {
		ID string `json:"id"`
	}
	query := `
		SELECT id
		FROM duplicate_tasks
		WHERE status NOT IN ('完成', '失败')
		ORDER BY created_at ASC
		LIMIT 100
	`
	if err := s.DB.QueryJSON(query, &rows); err != nil {
		return err
	}
	if len(rows) == 0 {
		return nil
	}
	recoveredIDs := make([]string, 0, len(rows))
	for _, row := range rows {
		msg := "任务在上次运行中未正常结束，系统启动后已自动标记失败，请重新发起。"
		if err := s.updateTaskStatus(row.ID, "失败", 100, &msg, nil, nil, nil, nil, nil, strPtr("failed")); err != nil {
			return err
		}
		recoveredIDs = append(recoveredIDs, row.ID)
	}
	log.Printf("[duplicate] recovered incomplete tasks as failed count=%d task_ids=%s", len(recoveredIDs), strings.Join(recoveredIDs, ","))
	return nil
}

func (s *Service) workerLoop() {
	for taskID := range s.queue {
		s.processTask(taskID)
	}
}

func (s *Service) processTask(taskID string) {
	defer func() {
		if recovered := recover(); recovered != nil {
			msg := fmt.Sprintf("查重任务执行失败: %v", recovered)
			log.Printf("[duplicate] task failed panic task_id=%s error=%v", taskID, recovered)
			_ = s.updateTaskStatus(taskID, "失败", 100, &msg, nil, nil, nil, nil, nil, strPtr("failed"))
		}
	}()

	startedAt := time.Now()
	log.Printf("[duplicate] start task_id=%s", taskID)
	task, found, err := s.getTask(taskID)
	if err != nil || !found {
		log.Printf("[duplicate] task load skipped task_id=%s found=%v error=%v", taskID, found, err)
		return
	}
	if err := s.updateTaskStatus(task.ID, "解析中", 10, nil, nil, nil, nil, nil, nil, nil); err != nil {
		log.Printf("[duplicate] update parsing status failed task_id=%s error=%v", task.ID, err)
		return
	}

	absoluteSourcePath := task.SourceStoragePath
	if !filepath.IsAbs(absoluteSourcePath) {
		absoluteSourcePath = filepath.Join(s.Settings.DataDir, task.SourceStoragePath)
	}
	log.Printf("[duplicate] parsing task_id=%s source=%s", task.ID, absoluteSourcePath)
	parsed, parseErr := documentparser.ParseDocument(absoluteSourcePath, task.SourceExtension)
	if parseErr != nil {
		msg := "查重任务执行失败: " + parseErr.Error()
		parseStatus := "failed"
		if strings.EqualFold(task.SourceExtension, ".pdf") && strings.Contains(parseErr.Error(), "OCR") {
			parseStatus = "requires_ocr"
		}
		log.Printf("[duplicate] parse failed task_id=%s error=%v", task.ID, parseErr)
		_ = s.updateTaskStatus(task.ID, "失败", 100, &msg, nil, nil, nil, nil, nil, strPtr(parseStatus))
		return
	}
	parseDiag := documentparser.BuildDiagnostics(parsed)
	log.Printf(
		"[duplicate] parsed task_id=%s engine=%s ocr_used=%v pages=%d non_empty_pages=%d text_chars=%d normalized_chars=%d comparable_paragraphs=%d garbled_lines=%d/%d garbled_rate=%.2f page_chars=%v",
		task.ID,
		parsed.Engine,
		parsed.OCRUsed,
		parsed.PageCount,
		parseDiag.NonEmptyPages,
		utf8Len(parsed.Text),
		parseDiag.NormalizedChars,
		len(splitParagraphsFromPages(parsed.PageTexts)),
		parseDiag.GarbledLines,
		parseDiag.TotalLines,
		parseDiag.GarbledRate,
		parseDiag.PageCharCounts,
	)
	pageCount := parsed.PageCount
	parseStatusValue := "success"
	parsedResultPath, err := parsedstore.Save(s.Settings.DataDir, filepath.ToSlash(filepath.Join("duplicate-tasks", task.ID)), parsedstore.Payload{
		Text:      parsed.Text,
		PageTexts: parsed.PageTexts,
		PageCount: parsed.PageCount,
	})
	if err != nil {
		msg := "查重任务执行失败: " + err.Error()
		log.Printf("[duplicate] save parsed payload failed task_id=%s error=%v", task.ID, err)
		_ = s.updateTaskStatus(task.ID, "失败", 100, &msg, nil, nil, nil, nil, nil, strPtr("failed"))
		return
	}
	if err := s.updateTaskStatus(task.ID, "查重中", 35, nil, &pageCount, strPtr(parsedResultPath), strPtr(parsedResultPath), nil, nil, &parseStatusValue); err != nil {
		log.Printf("[duplicate] update matching status failed task_id=%s error=%v", task.ID, err)
		return
	}

	// 生成查重任务的离线指纹（供后续 SimHash/MinHash 召回使用）。
	queryFP := fingerprintsvc.ComputeDocument(parsed.PageTexts)
	fpPath, fpErr := parsedstore.SaveFingerprint(
		s.Settings.DataDir,
		filepath.ToSlash(filepath.Join("duplicate-tasks", task.ID)),
		queryFP,
	)
	if fpErr != nil {
		log.Printf("[duplicate] save fingerprint failed task_id=%s error=%v", task.ID, fpErr)
		// 指纹保存失败不中断流程，退化为粗排全量比较。
	}
	_ = fpPath // fingerprint_path 写入待 Task 5 中在 updateTaskStatus 里使用

	log.Printf("[duplicate] matching task_id=%s parsed_path=%s", task.ID, parsedResultPath)
	parsedTextSHA256 := documentparser.NormalizedTextSHA256(parsed.Text)
	results, err := s.matchAgainstArchive(task.ID, parsed.Text, parsed.PageTexts, task.SourceSHA256, parsedTextSHA256, queryFP)
	if err != nil {
		msg := "查重任务执行失败: " + err.Error()
		log.Printf("[duplicate] match failed task_id=%s error=%v", task.ID, err)
		_ = s.updateTaskStatus(task.ID, "失败", 100, &msg, nil, nil, nil, nil, nil, strPtr("failed"))
		return
	}
	log.Printf("[duplicate] matched task_id=%s result_count=%d", task.ID, len(results))

	if err := s.updateTaskStatus(task.ID, "生成报告中", 80, nil, nil, nil, nil, nil, nil, nil); err != nil {
		log.Printf("[duplicate] update reporting status failed task_id=%s error=%v", task.ID, err)
		return
	}
	htmlPath, err := s.writeHTMLReport(task, parsed.Text, results)
	if err != nil {
		msg := "查重任务执行失败: " + err.Error()
		log.Printf("[duplicate] report failed task_id=%s error=%v", task.ID, err)
		_ = s.updateTaskStatus(task.ID, "失败", 100, &msg, nil, nil, nil, nil, nil, nil)
		return
	}

	elapsedMs := int(time.Since(startedAt).Milliseconds())
	if err := s.updateTaskStatus(task.ID, "完成", 100, nil, nil, nil, nil, &htmlPath, nil, nil, &elapsedMs); err != nil {
		log.Printf("[duplicate] update completed status failed task_id=%s error=%v", task.ID, err)
		return
	}
	log.Printf("[duplicate] completed task_id=%s elapsed_ms=%d report=%s", task.ID, elapsedMs, htmlPath)
	if creator := s.mustGetTaskCreator(task.ID); creator != nil {
		_ = s.AuditService.Append(creator, "duplicate_task.completed", "duplicate_task", task.ID, map[string]any{
			"result_count":      len(results),
			"report_html_path":  htmlPath,
			"report_generator":  "backend",
			"duplicate_results": len(results),
		})
	}
}

type taskRow struct {
	ID                string  `json:"id"`
	CreatedByUserID   string  `json:"created_by_user_id"`
	SourceFilename    string  `json:"source_filename"`
	SourceExtension   string  `json:"source_extension"`
	SourceMimeType    string  `json:"source_mime_type"`
	SourceStoragePath string  `json:"source_storage_path"`
	SourceSHA256      *string `json:"source_sha256"`
	SourcePageCount   int     `json:"source_page_count"`
	SourceParseStatus string  `json:"source_parse_status"`
	Status            string  `json:"status"`
	Progress          int     `json:"progress"`
	ElapsedMs         *int    `json:"elapsed_ms"`
	ErrorMessage      *string `json:"error_message"`
	ReportHTMLPath    *string `json:"report_html_path"`
	ReportPDFPath     *string `json:"report_pdf_path"`
	CreatedAt         string  `json:"created_at"`
	UpdatedAt         string  `json:"updated_at"`
}

type duplicateResultRow struct {
	ID              string           `json:"id"`
	ProjectID       string           `json:"project_id"`
	ProjectFileID   string           `json:"project_file_id"`
	CoarseScore     float64          `json:"coarse_score"`
	DuplicateRate   float64          `json:"duplicate_rate"`
	SummaryExcerpt  string           `json:"summary_excerpt"`
	MatchedSegments []map[string]any `json:"matched_segments"`
	CreatedAt       string           `json:"created_at"`
}

type projectFileCandidate struct {
	ID               string `json:"id"`
	ProjectID        string `json:"project_id"`
	ProjectCode      string `json:"project_code"`
	ProjectName      string `json:"project_name"`
	Kind             string `json:"kind"`
	Filename         string `json:"filename"`
	Version          int    `json:"version"`
	SHA256           string `json:"sha256"`
	ParsedTextSHA256 string `json:"parsed_text_sha256"`
	ParsedText       string `json:"parsed_text"`
	FingerprintPath  string `json:"fingerprint_path"`
}

func (s *Service) getTask(taskID string) (models.DuplicateTaskRead, bool, error) {
	var rows []taskRow
	query := fmt.Sprintf(`
		SELECT id, created_by_user_id, source_filename, source_extension, source_mime_type, source_storage_path,
		       source_sha256, source_page_count, source_parse_status, status, progress, elapsed_ms, error_message,
		       report_html_path, report_pdf_path, created_at, updated_at
		FROM duplicate_tasks
		WHERE id = %s
		LIMIT 1
	`, db.Quote(taskID))
	if err := s.DB.QueryJSON(query, &rows); err != nil {
		return models.DuplicateTaskRead{}, false, err
	}
	if len(rows) == 0 {
		return models.DuplicateTaskRead{}, false, nil
	}
	results, err := s.getTaskResults(taskID)
	if err != nil {
		return models.DuplicateTaskRead{}, false, err
	}
	row := rows[0]
	return models.DuplicateTaskRead{
		DuplicateTaskListItem: models.DuplicateTaskListItem{
			ID:                row.ID,
			SourceFilename:    row.SourceFilename,
			SourceExtension:   row.SourceExtension,
			SourceParseStatus: row.SourceParseStatus,
			Status:            row.Status,
			Progress:          row.Progress,
			ElapsedMs:         row.ElapsedMs,
			ErrorMessage:      row.ErrorMessage,
			CreatedAt:         row.CreatedAt,
			UpdatedAt:         row.UpdatedAt,
		},
		SourcePageCount:   row.SourcePageCount,
		SourceStoragePath: row.SourceStoragePath,
		SourceSHA256:      row.SourceSHA256,
		ReportHTMLPath:    row.ReportHTMLPath,
		ReportPDFPath:     row.ReportPDFPath,
		Results:           results,
	}, true, nil
}

func (s *Service) getTaskResults(taskID string) ([]models.DuplicateResultRead, error) {
	type row struct {
		ID              string  `json:"id"`
		ProjectID       string  `json:"project_id"`
		ProjectFileID   string  `json:"project_file_id"`
		CoarseScore     float64 `json:"coarse_score"`
		DuplicateRate   float64 `json:"duplicate_rate"`
		SummaryExcerpt  string  `json:"summary_excerpt"`
		MatchedSegments string  `json:"matched_segments"`
		CreatedAt       string  `json:"created_at"`
	}
	var rows []row
	query := fmt.Sprintf(`
		SELECT id, project_id, project_file_id, coarse_score, duplicate_rate, summary_excerpt, matched_segments, created_at
		FROM duplicate_results
		WHERE duplicate_task_id = %s
		ORDER BY duplicate_rate DESC, created_at ASC
	`, db.Quote(taskID))
	if err := s.DB.QueryJSON(query, &rows); err != nil {
		return nil, err
	}
	results := make([]models.DuplicateResultRead, 0, len(rows))
	for _, item := range rows {
		var matched []map[string]any
		_ = json.Unmarshal([]byte(defaultJSONArray(item.MatchedSegments)), &matched)
		results = append(results, models.DuplicateResultRead{
			ID:              item.ID,
			ProjectID:       item.ProjectID,
			ProjectFileID:   item.ProjectFileID,
			CoarseScore:     item.CoarseScore,
			DuplicateRate:   item.DuplicateRate,
			SummaryExcerpt:  item.SummaryExcerpt,
			MatchedSegments: matched,
			CreatedAt:       item.CreatedAt,
		})
	}
	return results, nil
}

func (s *Service) updateTaskStatus(taskID, status string, progress int, errorMessage *string, sourcePageCount *int, sourcePageTextsJSON *string, sourceText *string, reportHTMLPath *string, reportPDFPath *string, sourceParseStatus *string, elapsedMs ...*int) error {
	setParts := []string{
		"status = " + db.Quote(status),
		fmt.Sprintf("progress = %d", progress),
		"updated_at = CURRENT_TIMESTAMP",
	}
	if errorMessage != nil {
		setParts = append(setParts, "error_message = "+db.QuoteNullable(errorMessage))
	}
	if sourcePageCount != nil {
		setParts = append(setParts, fmt.Sprintf("source_page_count = %d", *sourcePageCount))
	}
	if sourcePageTextsJSON != nil {
		setParts = append(setParts, "source_page_texts = "+db.Quote(*sourcePageTextsJSON))
	}
	if sourceText != nil {
		setParts = append(setParts, "source_text = "+db.Quote(*sourceText))
	}
	if reportHTMLPath != nil {
		setParts = append(setParts, "report_html_path = "+db.QuoteNullable(reportHTMLPath))
	}
	if reportPDFPath != nil {
		setParts = append(setParts, "report_pdf_path = "+db.QuoteNullable(reportPDFPath))
	}
	if sourceParseStatus != nil {
		setParts = append(setParts, "source_parse_status = "+db.Quote(*sourceParseStatus))
	}
	if len(elapsedMs) > 0 && elapsedMs[0] != nil {
		setParts = append(setParts, fmt.Sprintf("elapsed_ms = %d", *elapsedMs[0]))
	}
	query := fmt.Sprintf(`UPDATE duplicate_tasks SET %s WHERE id = %s`, strings.Join(setParts, ", "), db.Quote(taskID))
	return s.DB.Exec(query)
}

func (s *Service) matchAgainstArchive(taskID, queryText string, queryPages []string, sourceSHA256 *string, queryParsedTextSHA256 string, queryFP parsedstore.Fingerprint) ([]models.DuplicateResultRead, error) {
	queryText = documentparser.NormalizeText(queryText)
	if queryText == "" {
		return []models.DuplicateResultRead{}, nil
	}
	queryPages = normalizeComparePages(queryText, queryPages)
	if err := s.DB.Exec(fmt.Sprintf(`DELETE FROM duplicate_results WHERE duplicate_task_id = %s`, db.Quote(taskID))); err != nil {
		return nil, err
	}
	var corpus []projectFileCandidate
	sql := `
		SELECT pf.id, pf.project_id, p.project_code, p.project_name, pf.kind, pf.filename, pf.version,
		       pf.sha256, pf.parsed_text_sha256, pf.parsed_text, pf.fingerprint_path
		FROM project_files pf
		JOIN projects p ON p.id = pf.project_id
		WHERE pf.is_current = 1
		  AND pf.parse_status = 'success'
		  AND (pf.kind LIKE '%任务书%')
	`
	if err := s.DB.QueryJSON(sql, &corpus); err != nil {
		return nil, err
	}
	log.Printf("[duplicate] corpus loaded task_id=%s candidate_files=%d", taskID, len(corpus))

	// ── 并发加载 corpus 指纹 / 文本 ──────────────────────────────────────────
	type corpusEntry struct {
		item        projectFileCandidate
		payload     parsedstore.Payload
		fp          parsedstore.Fingerprint
		hasFP       bool
		corpusText  string
		corpusPages []string
		exactHash   bool
	}
	entries := make([]corpusEntry, len(corpus))
	var wg sync.WaitGroup
	sem := make(chan struct{}, 8) // 最多 8 个并发 IO
	for i, item := range corpus {
		wg.Add(1)
		go func(idx int, it projectFileCandidate) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()

			payload, err := parsedstore.Load(s.Settings.DataDir, it.ParsedText)
			if err != nil {
				return
			}
			text := documentparser.NormalizeText(payload.Text)
			if text == "" {
				return
			}
			fp, _ := parsedstore.LoadFingerprint(s.Settings.DataDir, it.FingerprintPath)
			exact := (queryParsedTextSHA256 != "" &&
				strings.EqualFold(strings.TrimSpace(queryParsedTextSHA256), strings.TrimSpace(it.ParsedTextSHA256))) ||
				(sourceSHA256 != nil && it.SHA256 != "" &&
					strings.EqualFold(strings.TrimSpace(*sourceSHA256), strings.TrimSpace(it.SHA256)))

			entries[idx] = corpusEntry{
				item:        it,
				payload:     payload,
				fp:          fp,
				hasFP:       fp.DocSimhash != 0,
				corpusText:  text,
				corpusPages: normalizeComparePages(text, payload.PageTexts),
				exactHash:   exact,
			}
		}(i, item)
	}
	wg.Wait()

	// ── SimHash + MinHash 双路召回 ────────────────────────────────────────────
	// 若 query 指纹可用，先做召回缩减；否则全量进精排。
	const (
		simhashThreshold = 12 // 汉明距离 ≤ 12
		topKMultiplier   = 3  // MinHash top K*3
	)

	type scored struct {
		entry       corpusEntry
		coarseScore float64
		fineScore   float64
		segments    []map[string]any
		summary     string
	}

	// 根据 queryFP 是否可用决定候选集合。
	candidateIndexes := make([]int, 0, len(entries))
	for i, e := range entries {
		if e.corpusText == "" {
			continue
		}
		candidateIndexes = append(candidateIndexes, i)
	}

	if queryFP.DocSimhash != 0 && len(candidateIndexes) > s.Settings.DuplicateTopK*topKMultiplier {
		// SimHash 汉明距离 ≤ threshold 的强候选。
		simhashCands := make(map[int]struct{}, 32)
		for _, idx := range candidateIndexes {
			e := entries[idx]
			if e.hasFP && fingerprintsvc.HammingDistance(queryFP.DocSimhash, e.fp.DocSimhash) <= simhashThreshold {
				simhashCands[idx] = struct{}{}
			}
		}
		// MinHash Jaccard top K*3。
		type mhScore struct {
			idx   int
			score float64
		}
		mhScores := make([]mhScore, 0, len(candidateIndexes))
		for _, idx := range candidateIndexes {
			e := entries[idx]
			if e.hasFP {
				j := fingerprintsvc.EstimateJaccard(queryFP.MinHashSig, e.fp.MinHashSig)
				mhScores = append(mhScores, mhScore{idx: idx, score: j})
			}
		}
		sort.Slice(mhScores, func(i, j int) bool { return mhScores[i].score > mhScores[j].score })
		topN := s.Settings.DuplicateTopK * topKMultiplier
		for i := 0; i < topN && i < len(mhScores); i++ {
			simhashCands[mhScores[i].idx] = struct{}{}
		}
		// exact hash 候选无论如何都保留。
		for _, idx := range candidateIndexes {
			if entries[idx].exactHash {
				simhashCands[idx] = struct{}{}
			}
		}
		reduced := make([]int, 0, len(simhashCands))
		for idx := range simhashCands {
			reduced = append(reduced, idx)
		}
		sort.Ints(reduced)
		candidateIndexes = reduced
		log.Printf("[duplicate] recall task_id=%s total=%d recalled=%d", taskID, len(corpus), len(candidateIndexes))
	}

	// ── 批量粗排：避免对每个候选重复 Load/重复算分 ───────────────────────────────
	type coarseCandidate struct {
		idx   int
		score float64
	}
	coarseScores := make(map[int]float64, len(candidateIndexes))
	batchIndexes := make([]int, 0, len(candidateIndexes))
	batchTexts := make([]string, 0, len(candidateIndexes))
	batchFPs := make([]parsedstore.Fingerprint, 0, len(candidateIndexes))
	idfCorpusTexts := make([]string, 0, len(candidateIndexes))
	for _, idx := range candidateIndexes {
		e := entries[idx]
		if e.exactHash {
			coarseScores[idx] = 1
			continue
		}
		if e.corpusText == "" {
			continue
		}
		batchIndexes = append(batchIndexes, idx)
		batchTexts = append(batchTexts, e.corpusText)
		batchFPs = append(batchFPs, e.fp)
		idfCorpusTexts = append(idfCorpusTexts, e.corpusText)
	}
	if len(batchIndexes) > 0 {
		idf, corpusN := fingerprintsvc.BuildIDF(idfCorpusTexts)
		batchScores := fingerprintsvc.CombinedCoarseScore(queryText, queryFP, batchTexts, batchFPs, idf, corpusN)
		for i, idx := range batchIndexes {
			coarseScores[idx] = batchScores[i]
		}
	}
	coarseRanked := make([]coarseCandidate, 0, len(candidateIndexes))
	for _, idx := range candidateIndexes {
		score := coarseScores[idx]
		if score < s.Settings.DuplicateCandidateThreshold && !entries[idx].exactHash {
			continue
		}
		coarseRanked = append(coarseRanked, coarseCandidate{idx: idx, score: score})
	}
	sort.Slice(coarseRanked, func(i, j int) bool { return coarseRanked[i].score > coarseRanked[j].score })
	maxFineCompare := maxInt(s.Settings.DuplicateTopK*2, 8)
	if len(coarseRanked) > maxFineCompare {
		coarseRanked = coarseRanked[:maxFineCompare]
	}
	log.Printf("[duplicate] coarse rank task_id=%s candidate_total=%d kept_for_fine=%d query_pages=%d query_chars=%d", taskID, len(candidateIndexes), len(coarseRanked), len(queryPages), utf8Len(queryText))

	// ── 精排 ─────────────────────────────────────────────────────────────────
	scoredRows := make([]scored, 0)
	for _, candidate := range coarseRanked {
		idx := candidate.idx
		e := entries[idx]
		coarseScore := candidate.score
		fineStartedAt := time.Now()
		log.Printf(
			"[duplicate] fine compare start task_id=%s file_id=%s exact_hash=%v coarse=%.4f query_pages=%d corpus_pages=%d query_chars=%d corpus_chars=%d",
			taskID,
			e.item.ID,
			e.exactHash,
			coarseScore,
			len(queryPages),
			len(e.corpusPages),
			utf8Len(queryText),
			utf8Len(e.corpusText),
		)
		fineScore, segments, summary := comparePages(queryPages, e.corpusPages, s.Settings.DuplicateParagraphThreshold, e.exactHash, queryFP, e.fp)
		log.Printf(
			"[duplicate] fine compare done task_id=%s file_id=%s fine=%.4f segments=%d elapsed_ms=%d",
			taskID,
			e.item.ID,
			fineScore,
			len(segments),
			time.Since(fineStartedAt).Milliseconds(),
		)
		if fineScore <= 0 || len(segments) == 0 {
			continue
		}
		scoredRows = append(scoredRows, scored{
			entry:       e,
			coarseScore: coarseScore,
			fineScore:   fineScore,
			segments:    segments,
			summary:     summary,
		})
	}
	sort.Slice(scoredRows, func(i, j int) bool {
		if scoredRows[i].fineScore == scoredRows[j].fineScore {
			return scoredRows[i].coarseScore > scoredRows[j].coarseScore
		}
		return scoredRows[i].fineScore > scoredRows[j].fineScore
	})

	bestByProject := make(map[string]scored)
	for _, item := range scoredRows {
		current, ok := bestByProject[item.entry.item.ProjectID]
		if !ok || item.fineScore > current.fineScore || (item.fineScore == current.fineScore && item.coarseScore > current.coarseScore) {
			bestByProject[item.entry.item.ProjectID] = item
		}
	}
	deduped := make([]scored, 0, len(bestByProject))
	for _, item := range bestByProject {
		deduped = append(deduped, item)
	}
	sort.Slice(deduped, func(i, j int) bool {
		if deduped[i].fineScore == deduped[j].fineScore {
			return deduped[i].coarseScore > deduped[j].coarseScore
		}
		return deduped[i].fineScore > deduped[j].fineScore
	})
	if len(deduped) > s.Settings.DuplicateTopK {
		deduped = deduped[:s.Settings.DuplicateTopK]
	}
	for _, item := range deduped {
		segmentsJSON, _ := json.Marshal(item.segments)
		insert := fmt.Sprintf(`
			INSERT INTO duplicate_results (
				id, duplicate_task_id, project_id, project_file_id, coarse_score, duplicate_rate, matched_segments, summary_excerpt, created_at, updated_at
			) VALUES (
				%s, %s, %s, %s, %.6f, %.6f, %s, %s, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP
			)
		`, newUUIDSQL(), db.Quote(taskID), db.Quote(item.entry.item.ProjectID), db.Quote(item.entry.item.ID), item.coarseScore, item.fineScore, db.Quote(string(segmentsJSON)), db.Quote(item.summary))
		if err := s.DB.Exec(insert); err != nil {
			return nil, err
		}
	}
	return s.getTaskResults(taskID)
}

func (s *Service) writeHTMLReport(task models.DuplicateTaskRead, sourceText string, results []models.DuplicateResultRead) (string, error) {
	reportDir := filepath.Join(s.Settings.ReportDir, "duplicate-tasks", task.ID)
	if err := os.MkdirAll(reportDir, 0o755); err != nil {
		return "", err
	}
	reportPath := filepath.Join(reportDir, "report.html")
	sourceMap, err := s.fetchReportSourceLabels(results)
	if err != nil {
		return "", err
	}
	queryEntries := buildQueryCentricEntries(results, sourceMap)
	totalChars := utf8Len(strings.ReplaceAll(strings.ReplaceAll(sourceText, " ", ""), "\n", ""))
	repeatedChars := 0
	maxMatchLength := 0
	for _, entry := range queryEntries {
		repeatedChars += entry.MaxMatchedChars
		if entry.MaxMatchLength > maxMatchLength {
			maxMatchLength = entry.MaxMatchLength
		}
	}
	if repeatedChars > totalChars {
		repeatedChars = totalChars
	}
	totalRate := 0.0
	if totalChars > 0 {
		totalRate = math.Min(1, float64(repeatedChars)/float64(totalChars))
	}
	risk := riskLevel(totalRate, len(queryEntries), maxMatchLength)

	var b strings.Builder
	b.WriteString("<!doctype html><html lang=\"zh-CN\"><head><meta charset=\"utf-8\"><title>查重报告 ")
	b.WriteString(html.EscapeString(task.ID))
	b.WriteString("</title><style>")
	b.WriteString(":root{--primary:#1f5fbf;--line:#d9e4f3;--bg:#f6f9ff;--text:#1f2d3d;--muted:#5f738f;--ok:#1a8f52;--warn:#b76f00;--danger:#b3261e}*{box-sizing:border-box}body{font-family:'PingFang SC','Microsoft YaHei',sans-serif;margin:0;color:var(--text);background:#fff}.page{width:1100px;margin:0 auto;padding:24px 28px 36px}.cover{border:1px solid var(--line);border-radius:12px;background:linear-gradient(145deg,#f8fbff,#eef4ff);padding:20px}h1{margin:0;color:#1849a9;font-size:28px}h2{color:#1f4ea2;margin:24px 0 12px}h3{margin:0 0 8px;color:#233b5e}.meta{margin-top:10px;display:grid;grid-template-columns:repeat(2,minmax(0,1fr));gap:8px 20px;font-size:13px}.cards{margin-top:16px;display:grid;grid-template-columns:repeat(4,minmax(0,1fr));gap:10px}.card{border:1px solid var(--line);border-left:4px solid var(--primary);border-radius:8px;background:#fff;padding:10px}.card .k{font-size:12px;color:var(--muted)}.card .v{margin-top:6px;font-size:24px;font-weight:700}.block{border:1px solid var(--line);border-radius:10px;background:var(--bg);padding:14px;margin-bottom:14px}.muted{color:var(--muted);font-size:13px}mark{background:#ffe8a3;color:#7a4e00;padding:0 2px;border-radius:3px}table{width:100%;border-collapse:collapse;background:#fff}th,td{border:1px solid var(--line);padding:8px;text-align:left;vertical-align:top;font-size:12px}th{background:#f2f7ff;color:#23457c}.risk-low{color:var(--ok)}.risk-mid{color:var(--warn)}.risk-high{color:var(--danger)}.summary{margin-top:12px;border:1px dashed var(--line);border-radius:8px;background:#fff;padding:10px 12px;font-size:13px;color:#38557f}.legend{display:flex;flex-wrap:wrap;gap:8px;margin-top:8px}.legend span{font-size:12px;background:#f2f7ff;border:1px solid var(--line);padding:2px 6px;border-radius:10px;color:#3a5a86}.q-block{border:1px solid var(--line);border-radius:10px;background:#fff;margin-bottom:12px;overflow:hidden}.q-head{background:#f4f8ff;padding:10px 12px;display:flex;justify-content:space-between;gap:12px;font-size:12px;color:#32527f}.q-main{padding:12px;font-size:13px;line-height:1.75}.q-sources{border-top:1px dashed var(--line);padding:10px 12px;background:#fbfdff}.foot{border-top:1px dashed var(--line);padding-top:12px;margin-top:20px;color:var(--muted);font-size:12px}")
	b.WriteString("</style></head><body><div class=\"page\">")
	b.WriteString("<section class=\"cover\"><h1>政府科研项目查重报告</h1><div class=\"meta\">")
	b.WriteString("<div><strong>报告编号：</strong>" + html.EscapeString(task.ID) + "</div>")
	b.WriteString("<div><strong>任务编号：</strong>" + html.EscapeString(task.ID) + "</div>")
	b.WriteString("<div><strong>生成时间：</strong>" + html.EscapeString(time.Now().Format("2006-01-02 15:04:05")) + "</div>")
	b.WriteString("<div><strong>文件名：</strong>" + html.EscapeString(task.SourceFilename) + "</div>")
	b.WriteString("<div><strong>文件 SHA256：</strong>" + html.EscapeString(stringValue(task.SourceSHA256, "-")) + "</div>")
	b.WriteString("<div><strong>算法版本：</strong>go-dedup-v3.1-consistent</div>")
	b.WriteString("</div><div class=\"cards\">")
	b.WriteString("<div class=\"card\"><div class=\"k\">总文字复制比</div><div class=\"v\">" + percent(totalRate) + "</div></div>")
	b.WriteString("<div class=\"card\"><div class=\"k\">重复字数</div><div class=\"v\">" + fmt.Sprintf("%d", repeatedChars) + "</div></div>")
	b.WriteString("<div class=\"card\"><div class=\"k\">风险等级</div><div class=\"v " + riskClass(risk) + "\">" + risk + "</div></div>")
	b.WriteString("<div class=\"card\"><div class=\"k\">命中项目数</div><div class=\"v\">" + fmt.Sprintf("%d", len(results)) + "</div></div>")
	b.WriteString("</div><div class=\"summary\">总字数 " + fmt.Sprintf("%d", totalChars) + " ｜ 重复字数 " + fmt.Sprintf("%d", repeatedChars) + " ｜ 命中片段 " + fmt.Sprintf("%d", len(queryEntries)) + " ｜ 最大连续命中 " + fmt.Sprintf("%d", maxMatchLength) + " 字</div></section>")

	b.WriteString("<h2>方法说明（可审计）</h2><section class=\"block\">")
	b.WriteString("<p class=\"muted\">粗粒度召回：字符 ngram 余弦、Jaccard、覆盖率融合；细粒度比对：段落级字符相似度与最长公共片段。</p>")
	b.WriteString("<p class=\"muted\">统计口径：总文字复制比 = 重复字数 / 总字数；重复字数来自每个送检片段的真实命中文本汇总。</p>")
	b.WriteString("<p class=\"muted\">阈值配置：候选阈值 " + fmt.Sprintf("%.2f", s.Settings.DuplicateCandidateThreshold) + "，段落阈值 " + fmt.Sprintf("%.2f", s.Settings.DuplicateParagraphThreshold) + "，TopK " + fmt.Sprintf("%d", s.Settings.DuplicateTopK) + "。</p>")
	b.WriteString("<div class=\"legend\"><span>对照模式：左送检文本 / 右来源文本</span><span>高亮：真实命中文本</span><span>解析产物：本地私有 sidecar 文件</span></div></section>")

	b.WriteString("<h2>命中项目总览</h2><section class=\"block\"><table><thead><tr><th>#</th><th>项目编号</th><th>项目名称</th><th>来源文件</th><th>重复率</th><th>重复字数(估)</th><th>命中段落</th></tr></thead><tbody>")
	if len(results) == 0 {
		b.WriteString("<tr><td colspan=\"7\">未发现疑似重复项目。</td></tr>")
	} else {
		for idx, item := range results {
			source := sourceMap[item.ProjectFileID]
			estimatedChars := matchedCharsFromSegments(item.MatchedSegments)
			b.WriteString("<tr><td>" + fmt.Sprintf("%d", idx+1) + "</td><td>" + html.EscapeString(source.ProjectCode) + "</td><td>" + html.EscapeString(source.ProjectName) + "</td><td>" + html.EscapeString(source.Filename) + " (v" + fmt.Sprintf("%d", source.Version) + ")</td><td>" + percent(item.DuplicateRate) + "</td><td>" + fmt.Sprintf("%d", estimatedChars) + "</td><td>" + fmt.Sprintf("%d", len(item.MatchedSegments)) + "</td></tr>")
		}
	}
	b.WriteString("</tbody></table></section>")

	b.WriteString("<h2>正文对照明细（段落唯一，来源多引文）</h2>")
	if len(queryEntries) == 0 {
		b.WriteString("<section class=\"block\">未发现高风险重复段落。</section>")
	} else {
		for _, entry := range queryEntries {
			b.WriteString("<section class=\"q-block\"><div class=\"q-head\"><span>段落相似度 " + percent(entry.MaxSimilarity) + "</span><span>连续命中 " + fmt.Sprintf("%d", entry.MaxMatchLength) + " 字</span><span>来源数量 " + fmt.Sprintf("%d", len(entry.Sources)) + "</span></div>")
			b.WriteString("<div class=\"q-main\">" + highlightHTMLByRanges(entry.QueryText, entry.QueryRanges) + "</div>")
			b.WriteString("<div class=\"q-sources\"><table><thead><tr><th>#</th><th>来源</th><th>页码</th><th>相似度</th><th>来源文本</th></tr></thead><tbody>")
			for idx, source := range entry.Sources {
				b.WriteString("<tr><td>" + fmt.Sprintf("%d", idx+1) + "</td><td>" + html.EscapeString(source.SourceLabel) + "</td><td>" + fmt.Sprintf("%d", source.SourcePage) + "</td><td>" + percent(source.Similarity) + "</td><td>" + highlightHTMLByRanges(source.SourceText, source.SourceRanges) + "</td></tr>")
			}
			b.WriteString("</tbody></table></div></section>")
		}
	}
	b.WriteString("<div class=\"foot\"><div><strong>审计尾注：</strong>处理耗时 " + fmt.Sprintf("%d", intValue(task.ElapsedMs)) + "ms，解析状态 " + html.EscapeString(task.SourceParseStatus) + "，任务状态 " + html.EscapeString(task.Status) + "。</div>")
	b.WriteString("<div>系统：" + html.EscapeString(s.Settings.AppName) + " ｜ 生成链路：duplicate_task/" + html.EscapeString(task.ID) + "</div>")
	b.WriteString("<div>算法版本：go-dedup-v3.1-consistent ｜ 候选阈值 " + fmt.Sprintf("%.2f", s.Settings.DuplicateCandidateThreshold) + " ｜ 段落阈值 " + fmt.Sprintf("%.2f", s.Settings.DuplicateParagraphThreshold) + " ｜ TopK " + fmt.Sprintf("%d", s.Settings.DuplicateTopK) + "</div></div>")
	b.WriteString("</div></body></html>")
	if err := os.WriteFile(reportPath, []byte(b.String()), 0o644); err != nil {
		return "", err
	}
	relative, err := filepath.Rel(s.Settings.DataDir, reportPath)
	if err != nil {
		return "", err
	}
	return filepath.ToSlash(relative), nil
}

type reportSource struct {
	ProjectID   string `json:"project_id"`
	ProjectCode string `json:"project_code"`
	ProjectName string `json:"project_name"`
	FileID      string `json:"file_id"`
	Filename    string `json:"filename"`
	Version     int    `json:"version"`
}

type queryReportEntry struct {
	QueryKey        string
	QueryText       string
	HighlightText   string
	MaxSimilarity   float64
	MaxMatchLength  int
	MaxMatchedChars int
	QueryStart      int
	QueryEnd        int
	QueryRanges     []textRange
	Sources         []queryReportSource
}

type queryReportSource struct {
	SourceLabel string
	SourcePage  int
	Similarity  float64
	SourceText  string
	SourceStart int
	SourceEnd   int
	SourceRanges []textRange
}

type textRange struct {
	Start int
	End   int
}

func (s *Service) fetchReportSourceLabels(results []models.DuplicateResultRead) (map[string]reportSource, error) {
	out := make(map[string]reportSource)
	if len(results) == 0 {
		return out, nil
	}
	ids := make([]string, 0, len(results))
	seen := map[string]struct{}{}
	for _, item := range results {
		if _, ok := seen[item.ProjectFileID]; ok {
			continue
		}
		seen[item.ProjectFileID] = struct{}{}
		ids = append(ids, db.Quote(item.ProjectFileID))
	}
	query := fmt.Sprintf(`
		SELECT pf.id AS file_id, pf.project_id, p.project_code, p.project_name, pf.filename, pf.version
		FROM project_files pf
		JOIN projects p ON p.id = pf.project_id
		WHERE pf.id IN (%s)
	`, strings.Join(ids, ", "))
	var rows []reportSource
	if err := s.DB.QueryJSON(query, &rows); err != nil {
		return nil, err
	}
	for _, row := range rows {
		out[row.FileID] = row
	}
	return out, nil
}

func buildQueryCentricEntries(results []models.DuplicateResultRead, sourceMap map[string]reportSource) []queryReportEntry {
	grouped := map[string]*queryReportEntry{}
	for _, item := range results {
		source := sourceMap[item.ProjectFileID]
		label := fmt.Sprintf("[%s] %s / %s", source.ProjectCode, source.ProjectName, source.Filename)
		if strings.TrimSpace(label) == "[]  / " {
			label = item.ProjectFileID
		}
		for _, segment := range item.MatchedSegments {
			queryText := stringFromSegment(segment, "query_text")
			if strings.TrimSpace(queryText) == "" {
				continue
			}
			queryKey := stringFromSegment(segment, "query_key")
			if queryKey == "" {
				queryKey = fmt.Sprintf("%d:%s", intFromSegment(segment, "query_page"), queryText)
			}
			entry := grouped[queryKey]
			if entry == nil {
				entry = &queryReportEntry{
					QueryKey:        queryKey,
					QueryText:       queryText,
					HighlightText:   stringFromSegment(segment, "matched_text"),
					MaxSimilarity:   floatFromSegment(segment, "similarity"),
					MaxMatchLength:  intFromSegment(segment, "match_length"),
					MaxMatchedChars: intFromSegment(segment, "matched_chars"),
					QueryStart:      intFromSegment(segment, "query_start"),
					QueryEnd:        intFromSegment(segment, "query_end"),
					QueryRanges:     rangesFromSegment(segment, "query_ranges"),
				}
				grouped[queryKey] = entry
			}
			entry.MaxSimilarity = math.Max(entry.MaxSimilarity, floatFromSegment(segment, "similarity"))
			entry.MaxMatchLength = maxInt(entry.MaxMatchLength, intFromSegment(segment, "match_length"))
			entry.MaxMatchedChars = maxInt(entry.MaxMatchedChars, intFromSegment(segment, "matched_chars"))
			entry.QueryRanges = mergeTextRanges(append(entry.QueryRanges, rangesFromSegment(segment, "query_ranges")...))
			if intFromSegment(segment, "matched_chars") > utf8Len(entry.HighlightText) {
				entry.HighlightText = stringFromSegment(segment, "matched_text")
				entry.QueryStart = intFromSegment(segment, "query_start")
				entry.QueryEnd = intFromSegment(segment, "query_end")
			}
			entry.Sources = append(entry.Sources, queryReportSource{
				SourceLabel:  label,
				SourcePage:   intFromSegment(segment, "source_page"),
				Similarity:   floatFromSegment(segment, "similarity"),
				SourceText:   stringFromSegment(segment, "source_text"),
				SourceStart:  intFromSegment(segment, "source_start"),
				SourceEnd:    intFromSegment(segment, "source_end"),
				SourceRanges: rangesFromSegment(segment, "source_ranges"),
			})
		}
	}
	rows := make([]queryReportEntry, 0, len(grouped))
	for _, entry := range grouped {
		if len(entry.QueryRanges) == 0 {
			entry.QueryRanges = mergeTextRanges([]textRange{{Start: entry.QueryStart, End: entry.QueryEnd}})
		}
		for i := range entry.Sources {
			if len(entry.Sources[i].SourceRanges) == 0 {
				entry.Sources[i].SourceRanges = mergeTextRanges([]textRange{{Start: entry.Sources[i].SourceStart, End: entry.Sources[i].SourceEnd}})
			}
		}
		sort.Slice(entry.Sources, func(i, j int) bool {
			return entry.Sources[i].Similarity > entry.Sources[j].Similarity
		})
		rows = append(rows, *entry)
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].MaxSimilarity == rows[j].MaxSimilarity {
			return rows[i].MaxMatchLength > rows[j].MaxMatchLength
		}
		return rows[i].MaxSimilarity > rows[j].MaxSimilarity
	})
	return rows
}

func matchedCharsFromSegments(segments []map[string]any) int {
	total := 0
	for _, segment := range segments {
		total += intFromSegment(segment, "matched_chars")
	}
	return total
}

func riskLevel(rate float64, hitSegments int, maxMatchLength int) string {
	if rate >= 0.6 || (rate >= 0.45 && hitSegments >= 8) || maxMatchLength >= 220 {
		return "高"
	}
	if rate >= 0.3 || (rate >= 0.2 && hitSegments >= 5) || maxMatchLength >= 120 {
		return "中"
	}
	return "低"
}

func riskClass(risk string) string {
	if risk == "高" {
		return "risk-high"
	}
	if risk == "中" {
		return "risk-mid"
	}
	return "risk-low"
}

func maxDuplicateRate(results []models.DuplicateResultRead) float64 {
	top := 0.0
	for _, item := range results {
		if item.DuplicateRate > top {
			top = item.DuplicateRate
		}
	}
	return top
}

func (s *Service) mustGetTaskCreator(taskID string) *models.User {
	type row struct {
		Username    string `json:"username"`
		DisplayName string `json:"display_name"`
		RoleCode    string `json:"role_code"`
		RoleName    string `json:"role_name"`
		ID          string `json:"id"`
	}
	var rows []row
	query := fmt.Sprintf(`
		SELECT u.id, u.username, u.display_name, r.code AS role_code, r.name AS role_name
		FROM duplicate_tasks t
		JOIN users u ON u.id = t.created_by_user_id
		JOIN roles r ON r.id = u.role_id
		WHERE t.id = %s
		LIMIT 1
	`, db.Quote(taskID))
	if err := s.DB.QueryJSON(query, &rows); err != nil || len(rows) == 0 {
		return nil
	}
	return &models.User{
		ID:          rows[0].ID,
		Username:    rows[0].Username,
		DisplayName: rows[0].DisplayName,
		Role:        models.Role{Code: rows[0].RoleCode, Name: rows[0].RoleName},
	}
}

type paragraphUnit struct {
	text       string
	pageNumber int
	sequence   int
}

type compareMatch struct {
	score       float64
	queryText   string
	sourceText  string
	queryPage   int
	sourcePage  int
	querySeq    int
	sourceSeq   int
	matchLength int
	matchedText string
	queryStart  int
	queryEnd    int
	sourceStart int
	sourceEnd   int
	queryChars  int
}

func normalizeComparePages(text string, pages []string) []string {
	out := make([]string, 0, len(pages))
	for _, page := range pages {
		normalized := documentparser.NormalizePageText(page)
		if normalized != "" {
			out = append(out, normalized)
		}
	}
	if len(out) == 0 && strings.TrimSpace(text) != "" {
		out = []string{documentparser.NormalizePageText(text)}
	}
	return out
}

func splitParagraphsFromPages(pageTexts []string) []paragraphUnit {
	paragraphs := make([]paragraphUnit, 0)
	sequence := 0
	for pageIndex, pageText := range pageTexts {
		for _, part := range splitComparableBlocks(pageText) {
			cleaned := stripWhitespace(part)
			if utf8Len(cleaned) < minComparableChars {
				continue
			}
			if isTemplateNoise(cleaned) {
				continue
			}
			paragraphs = append(paragraphs, paragraphUnit{
				text:       cleaned,
				pageNumber: pageIndex + 1,
				sequence:   sequence,
			})
			sequence++
		}
	}
	return paragraphs
}

func splitComparableBlocks(text string) []string {
	normalized := strings.ReplaceAll(text, "\u00a0", " ")
	normalized = strings.ReplaceAll(normalized, "\r\n", "\n")
	normalized = strings.ReplaceAll(normalized, "\r", "\n")
	if normalized == "" {
		return nil
	}
	rawParagraphs := paragraphBreakRegexp.Split(normalized, -1)
	if len(rawParagraphs) == 1 {
		rawParagraphs = lineSplitRegexp.Split(normalized, -1)
	}
	blocks := make([]string, 0, len(rawParagraphs)*2)
	for _, rawParagraph := range rawParagraphs {
		paragraph := strings.TrimSpace(rawParagraph)
		if paragraph == "" {
			continue
		}
		if utf8Len(stripWhitespace(paragraph)) <= longParagraphChars {
			blocks = append(blocks, paragraph)
			continue
		}
		for _, sentence := range splitNaturalSentences(paragraph) {
			sentence = strings.TrimSpace(sentence)
			if sentence == "" {
				continue
			}
			if utf8Len(stripWhitespace(sentence)) <= longSentenceChars {
				blocks = append(blocks, sentence)
				continue
			}
			blocks = append(blocks, splitLongSentence(sentence)...)
		}
	}
	return blocks
}

func splitNaturalSentences(text string) []string {
	lines := lineSplitRegexp.Split(text, -1)
	out := make([]string, 0, len(lines)*2)
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		splitPoints := inlineSplitRegexp.Split(line, -1)
		if len(splitPoints) == 1 {
			out = append(out, line)
			continue
		}
		for _, sentence := range splitPoints {
			sentence = strings.TrimSpace(sentence)
			if sentence != "" {
				out = append(out, sentence)
			}
		}
	}
	return out
}

func splitLongSentence(text string) []string {
	runes := []rune(stripWhitespace(text))
	if len(runes) <= sentenceWindowChars {
		return []string{string(runes)}
	}
	out := make([]string, 0, (len(runes)/sentenceWindowStepChars)+1)
	for start := 0; start < len(runes); start += sentenceWindowStepChars {
		end := start + sentenceWindowChars
		if end > len(runes) {
			end = len(runes)
		}
		window := strings.TrimSpace(string(runes[start:end]))
		if utf8Len(window) >= minComparableChars {
			out = append(out, window)
		}
		if end == len(runes) {
			break
		}
	}
	return out
}

func stripWhitespace(text string) string {
	return whitespaceRegexp.ReplaceAllString(text, "")
}

func isTemplateNoise(text string) bool {
	for _, pattern := range []string{"目录", "附件", "联系人", "联系电话", "单位盖章", "年月日", "页眉", "页脚"} {
		if strings.Contains(text, pattern) {
			return true
		}
	}
	digits := 0
	for _, ch := range text {
		if unicode.IsDigit(ch) {
			digits++
		}
	}
	return float64(digits)/float64(maxInt(utf8Len(text), 1)) > 0.35
}

// comparePages 对两组页文本做精排比较，返回重复率、命中段落片段列表、摘要。
// 当 corpusFP.Paragraphs 可用时使用 trigram 倒排缩减候选段落对（O(n×k)，k≈5）；
// LCS 由 Rabin-Karp 二分法计算（O((n+m)logL)），替换原 O(n×m) DP。
func comparePages(queryPages, corpusPages []string, threshold float64, exactHash bool, queryFP, corpusFP parsedstore.Fingerprint) (float64, []map[string]any, string) {
	queryParas := splitParagraphsFromPages(queryPages)
	if len(queryParas) == 0 {
		return 0, nil, "未找到可比较段落。"
	}
	if exactHash {
		return compareExactHashParagraphs(queryParas)
	}

	// 构建 source 段落集合和 trigram 倒排索引。
	// 优先从 corpusFP.Paragraphs 取（已预处理），否则实时切分。
	type sourceUnit struct {
		text    string
		page    int
		tgSlice []string
	}
	var sourceParagraphs []sourceUnit
	if len(corpusFP.Paragraphs) > 0 {
		sourceParagraphs = make([]sourceUnit, 0, len(corpusFP.Paragraphs))
		for _, p := range corpusFP.Paragraphs {
			sourceParagraphs = append(sourceParagraphs, sourceUnit{
				text:    p.Text,
				page:    p.PageNumber,
				tgSlice: p.Trigrams,
			})
		}
	} else {
		corpusParas := splitParagraphsFromPages(corpusPages)
		if len(corpusParas) == 0 {
			return 0, nil, "未找到可比较段落。"
		}
		sourceParagraphs = make([]sourceUnit, 0, len(corpusParas))
		for _, p := range corpusParas {
			sourceParagraphs = append(sourceParagraphs, sourceUnit{
				text:    p.text,
				page:    p.pageNumber,
				tgSlice: fingerprintsvc.TrigramSetFromText(p.text),
			})
		}
	}

	// 构建 trigram → source 段落下标 的倒排索引。
	trigramIndex := make(map[string][]int, len(sourceParagraphs)*20)
	for i, s := range sourceParagraphs {
		for _, tg := range s.tgSlice {
			trigramIndex[tg] = append(trigramIndex[tg], i)
		}
	}

	type candidateScore struct {
		idx   int
		score float64
	}
	matches := make([]compareMatch, 0)
	totalQueryChars := 0
	bestMatchedCharsByQuerySeq := make(map[int]int, len(queryParas))
	const minTrigramHits = 2 // 至少共享 2 个 trigram 才进入段落对比

	for _, q := range queryParas {
		queryChars := utf8Len(q.text)
		totalQueryChars += queryChars

		qTrigrams := fingerprintsvc.TrigramSetFromText(q.text)
		// trigram 倒排：拿出候选 source 段落（通常 < 10 个）
		candidateIdxs := fingerprintsvc.CandidateParas(qTrigrams, trigramIndex, minTrigramHits)
		if len(candidateIdxs) == 0 {
			// 没有 trigram 命中时退化为全量 bigram 扫描（罕见，短段落保底）
			qSet := bigrams(q.text)
			qFreq := bigramFreq(q.text)
			for i := range sourceParagraphs {
				sSet := bigrams(sourceParagraphs[i].text)
				sFreq := bigramFreq(sourceParagraphs[i].text)
				if fastParagraphSimilarity(qSet, qFreq, sSet, sFreq) >= threshold {
					candidateIdxs = append(candidateIdxs, i)
				}
			}
		}

		qSet := bigrams(q.text)
		qFreq := bigramFreq(q.text)
		scoredCandidates := make([]candidateScore, 0, len(candidateIdxs))
		for _, idx := range candidateIdxs {
			sSet := bigrams(sourceParagraphs[idx].text)
			sFreq := bigramFreq(sourceParagraphs[idx].text)
			score := fastParagraphSimilarity(qSet, qFreq, sSet, sFreq)
			if score >= threshold {
				scoredCandidates = append(scoredCandidates, candidateScore{idx: idx, score: score})
			}
		}
		if len(scoredCandidates) == 0 {
			continue
		}
		sort.Slice(scoredCandidates, func(i, j int) bool { return scoredCandidates[i].score > scoredCandidates[j].score })
		bestScore := scoredCandidates[0].score
		kept := 0
		for _, candidate := range scoredCandidates {
			if kept >= maxSourceMatchesPerBlock {
				break
			}
			// 仅保留接近最佳结果的高置信来源，避免一个片段挂出过多弱来源。
			if candidate.score < math.Max(threshold, bestScore*0.88) {
				break
			}
			matchedText, queryStart, queryEnd, sourceStart, sourceEnd := extractMatchRegion(q.text, sourceParagraphs[candidate.idx].text)
			bestLength := utf8Len(matchedText)
			if bestLength < 20 {
				continue
			}
			if bestLength > bestMatchedCharsByQuerySeq[q.sequence] {
				bestMatchedCharsByQuerySeq[q.sequence] = bestLength
			}
			matches = append(matches, compareMatch{
				score:       candidate.score,
				queryText:   q.text,
				sourceText:  sourceParagraphs[candidate.idx].text,
				queryPage:   q.pageNumber,
				sourcePage:  sourceParagraphs[candidate.idx].page,
				querySeq:    q.sequence,
				sourceSeq:   candidate.idx,
				matchLength: bestLength,
				matchedText: matchedText,
				queryStart:  queryStart,
				queryEnd:    queryEnd,
				sourceStart: sourceStart,
				sourceEnd:   sourceEnd,
				queryChars:  queryChars,
			})
			kept++
		}
	}

	if len(matches) == 0 || totalQueryChars == 0 {
		return 0, nil, ""
	}
	totalMatchedChars := 0
	for _, matchedChars := range bestMatchedCharsByQuerySeq {
		totalMatchedChars += matchedChars
	}
	rate := math.Min(1, float64(totalMatchedChars)/float64(totalQueryChars))
	segments := mergeMatches(matches)
	if len(segments) == 0 {
		return 0, nil, ""
	}
	summary := stringFromSegment(segments[0], "matched_text")
	return rate, segments, summary
}

func compareExactHashParagraphs(queryParas []paragraphUnit) (float64, []map[string]any, string) {
	matches := make([]compareMatch, 0, len(queryParas))
	for _, para := range queryParas {
		matches = append(matches, compareMatch{
			score:       1,
			queryText:   para.text,
			sourceText:  para.text,
			queryPage:   para.pageNumber,
			sourcePage:  para.pageNumber,
			querySeq:    para.sequence,
			sourceSeq:   para.sequence,
			matchLength: utf8Len(para.text),
			matchedText: para.text,
			queryStart:  0,
			queryEnd:    utf8Len(para.text),
			sourceStart: 0,
			sourceEnd:   utf8Len(para.text),
			queryChars:  utf8Len(para.text),
		})
	}
	segments := mergeMatches(matches)
	if len(segments) == 0 {
		return 0, nil, ""
	}
	return 1, segments, stringFromSegment(segments[0], "matched_text")
}

func mergeMatches(matches []compareMatch) []map[string]any {
	if len(matches) == 0 {
		return nil
	}
	sort.Slice(matches, func(i, j int) bool {
		if matches[i].querySeq == matches[j].querySeq {
			return matches[i].sourceSeq < matches[j].sourceSeq
		}
		return matches[i].querySeq < matches[j].querySeq
	})

	type mergedBlock struct {
		queryText   []string
		sourceText  []string
		queryTextLen int
		sourceTextLen int
		queryPage   int
		sourcePage  int
		startSeq    int
		endSeq      int
		startSource int
		endSource   int
		scoreSum    float64
		partCount   int
		matchLength int
		matchedChars int
		queryChars  int
		matchedText string
		queryStart  int
		queryEnd    int
		sourceStart int
		sourceEnd   int
		queryRanges []textRange
		sourceRanges []textRange
	}

	flush := func(block mergedBlock, output *[]map[string]any) {
		if block.partCount == 0 {
			return
		}
			*output = append(*output, map[string]any{
				"query_text":        strings.Join(block.queryText, "\n"),
				"source_text":       strings.Join(block.sourceText, "\n"),
				"score":             block.scoreSum / float64(block.partCount),
				"similarity":        block.scoreSum / float64(block.partCount),
				"match_length":      block.matchLength,
				"matched_text":      block.matchedText,
				"matched_chars":     block.matchedChars,
				"query_chars":       block.queryChars,
				"query_page":        block.queryPage,
				"source_page":       block.sourcePage,
				"query_start":       block.queryStart,
				"query_end":         block.queryEnd,
				"source_start":      block.sourceStart,
				"source_end":        block.sourceEnd,
				"query_ranges":      rangesToSegment(block.queryRanges),
				"source_ranges":     rangesToSegment(block.sourceRanges),
				"query_block_span":  fmt.Sprintf("%d-%d", block.startSeq, block.endSeq),
				"source_block_span": fmt.Sprintf("%d-%d", block.startSource, block.endSource),
				"query_key":         fmt.Sprintf("%d:%d-%d", block.queryPage, block.startSeq, block.endSeq),
			})
		}

	segments := make([]map[string]any, 0, min(maxReportSegments, len(matches)))
	current := mergedBlock{}
	for _, item := range matches {
		if current.partCount == 0 {
			current = mergedBlock{
				queryText:   []string{item.queryText},
				sourceText:  []string{item.sourceText},
				queryTextLen: utf8Len(item.queryText),
				sourceTextLen: utf8Len(item.sourceText),
				queryPage:   item.queryPage,
				sourcePage:  item.sourcePage,
				startSeq:    item.querySeq,
				endSeq:      item.querySeq,
				startSource: item.sourceSeq,
				endSource:   item.sourceSeq,
				scoreSum:    item.score,
				partCount:   1,
				matchLength: item.matchLength,
				matchedChars: item.matchLength,
				queryChars:  item.queryChars,
				matchedText: item.matchedText,
				queryStart:  item.queryStart,
				queryEnd:    item.queryEnd,
				sourceStart: item.sourceStart,
				sourceEnd:   item.sourceEnd,
				queryRanges: mergeTextRanges([]textRange{{Start: item.queryStart, End: item.queryEnd}}),
				sourceRanges: mergeTextRanges([]textRange{{Start: item.sourceStart, End: item.sourceEnd}}),
			}
			continue
		}
		contiguous := item.querySeq == current.endSeq+1 &&
			item.sourceSeq-current.endSource <= 2 &&
			item.queryPage == current.queryPage &&
			item.sourcePage == current.sourcePage &&
			current.matchLength < 1200
		if contiguous {
			queryOffset := current.queryTextLen
			sourceOffset := current.sourceTextLen
			if len(current.queryText) > 0 {
				queryOffset++
			}
			if len(current.sourceText) > 0 {
				sourceOffset++
			}
			current.queryText = append(current.queryText, item.queryText)
			current.sourceText = append(current.sourceText, item.sourceText)
			current.queryTextLen = queryOffset + utf8Len(item.queryText)
			current.sourceTextLen = sourceOffset + utf8Len(item.sourceText)
			current.endSeq = item.querySeq
			current.endSource = item.sourceSeq
			current.scoreSum += item.score
			current.partCount++
			current.matchLength += item.matchLength
			current.matchedChars += item.matchLength
			current.queryChars += item.queryChars
			current.queryRanges = mergeTextRanges(append(current.queryRanges, textRange{Start: queryOffset + item.queryStart, End: queryOffset + item.queryEnd}))
			current.sourceRanges = mergeTextRanges(append(current.sourceRanges, textRange{Start: sourceOffset + item.sourceStart, End: sourceOffset + item.sourceEnd}))
			if item.matchLength > utf8Len(current.matchedText) && item.matchedText != "" {
				current.matchedText = item.matchedText
				current.queryStart = queryOffset + item.queryStart
				current.queryEnd = queryOffset + item.queryEnd
				current.sourceStart = sourceOffset + item.sourceStart
				current.sourceEnd = sourceOffset + item.sourceEnd
			}
			continue
		}
		flush(current, &segments)
		current = mergedBlock{
			queryText:   []string{item.queryText},
			sourceText:  []string{item.sourceText},
			queryTextLen: utf8Len(item.queryText),
			sourceTextLen: utf8Len(item.sourceText),
			queryPage:   item.queryPage,
			sourcePage:  item.sourcePage,
			startSeq:    item.querySeq,
			endSeq:      item.querySeq,
			startSource: item.sourceSeq,
			endSource:   item.sourceSeq,
			scoreSum:    item.score,
			partCount:   1,
			matchLength: item.matchLength,
			matchedChars: item.matchLength,
			queryChars:  item.queryChars,
			matchedText: item.matchedText,
			queryStart:  item.queryStart,
			queryEnd:    item.queryEnd,
			sourceStart: item.sourceStart,
			sourceEnd:   item.sourceEnd,
			queryRanges: mergeTextRanges([]textRange{{Start: item.queryStart, End: item.queryEnd}}),
			sourceRanges: mergeTextRanges([]textRange{{Start: item.sourceStart, End: item.sourceEnd}}),
		}
	}
	flush(current, &segments)
	sort.Slice(segments, func(i, j int) bool {
		iScore := floatFromSegment(segments[i], "similarity")
		jScore := floatFromSegment(segments[j], "similarity")
		if iScore == jScore {
			return intFromSegment(segments[i], "match_length") > intFromSegment(segments[j], "match_length")
		}
		return iScore > jScore
	})
	if len(segments) > maxReportSegments {
		segments = segments[:maxReportSegments]
	}
	return segments
}

func bigramCoarseScore(query, corpus string) float64 {
	cosine := cosineScore(query, corpus)
	jaccard := jaccardScore(query, corpus)
	coverage := containmentScore(query, corpus)
	return (0.45 * cosine) + (0.3 * jaccard) + (0.25 * coverage)
}

func fastParagraphSimilarity(setA map[string]struct{}, freqA map[string]float64, setB map[string]struct{}, freqB map[string]float64) float64 {
	cosine := cosineScoreFromFreq(freqA, freqB)
	jaccard := jaccardScoreFromSets(setA, setB)
	coverage := containmentScoreFromSets(setA, setB)
	return (0.5 * cosine) + (0.3 * jaccard) + (0.2 * coverage)
}

func jaccardScore(a, b string) float64 {
	setA := bigrams(a)
	setB := bigrams(b)
	return jaccardScoreFromSets(setA, setB)
}

func jaccardScoreFromSets(setA, setB map[string]struct{}) float64 {
	if len(setA) == 0 || len(setB) == 0 {
		return 0
	}
	inter := 0
	union := map[string]struct{}{}
	for key := range setA {
		union[key] = struct{}{}
		if _, ok := setB[key]; ok {
			inter++
		}
	}
	for key := range setB {
		union[key] = struct{}{}
	}
	return float64(inter) / float64(len(union))
}

func containmentScore(a, b string) float64 {
	setA := bigrams(a)
	setB := bigrams(b)
	return containmentScoreFromSets(setA, setB)
}

func containmentScoreFromSets(setA, setB map[string]struct{}) float64 {
	if len(setA) == 0 || len(setB) == 0 {
		return 0
	}
	inter := 0
	for key := range setA {
		if _, ok := setB[key]; ok {
			inter++
		}
	}
	minSet := len(setA)
	if len(setB) < minSet {
		minSet = len(setB)
	}
	if minSet == 0 {
		return 0
	}
	return float64(inter) / float64(minSet)
}

func cosineScore(a, b string) float64 {
	vecA := bigramFreq(a)
	vecB := bigramFreq(b)
	return cosineScoreFromFreq(vecA, vecB)
}

func cosineScoreFromFreq(vecA, vecB map[string]float64) float64 {
	if len(vecA) == 0 || len(vecB) == 0 {
		return 0
	}
	dot := 0.0
	normA := 0.0
	normB := 0.0
	for key, valueA := range vecA {
		normA += valueA * valueA
		if valueB, ok := vecB[key]; ok {
			dot += valueA * valueB
		}
	}
	for _, valueB := range vecB {
		normB += valueB * valueB
	}
	if normA == 0 || normB == 0 {
		return 0
	}
	return dot / (math.Sqrt(normA) * math.Sqrt(normB))
}

func normalizedLCSScore(a, b string) float64 {
	minLen := len([]rune(a))
	if len([]rune(b)) < minLen {
		minLen = len([]rune(b))
	}
	if minLen == 0 {
		return 0
	}
	if len([]rune(a))*len([]rune(b)) > maxLCSMatrixCells {
		return 0
	}
	lcs := longestCommonSubstringLength(a, b)
	return float64(lcs) / float64(minLen)
}

func bigrams(text string) map[string]struct{} {
	runes := []rune(text)
	if len(runes) < 2 {
		return map[string]struct{}{text: {}}
	}
	out := make(map[string]struct{}, len(runes)-1)
	for i := 0; i < len(runes)-1; i++ {
		out[string(runes[i:i+2])] = struct{}{}
	}
	return out
}

func bigramFreq(text string) map[string]float64 {
	runes := []rune(text)
	if len(runes) < 2 {
		if len(runes) == 0 {
			return map[string]float64{}
		}
		return map[string]float64{string(runes): 1}
	}
	out := make(map[string]float64, len(runes)-1)
	for i := 0; i < len(runes)-1; i++ {
		out[string(runes[i:i+2])]++
	}
	return out
}

func defaultJSONArray(value string) string {
	if strings.TrimSpace(value) == "" {
		return "[]"
	}
	return value
}

func highlightHTML(text, matched string) string {
	if strings.TrimSpace(matched) == "" {
		return html.EscapeString(text)
	}
	rText := []rune(text)
	rMatched := []rune(matched)
	if len(rMatched) == 0 {
		return html.EscapeString(text)
	}
	idx := runeIndex(rText, rMatched)
	if idx < 0 {
		return html.EscapeString(text)
	}
	before := html.EscapeString(string(rText[:idx]))
	marked := "<mark>" + html.EscapeString(string(rMatched)) + "</mark>"
	after := html.EscapeString(string(rText[idx+len(rMatched):]))
	return before + marked + after
}

func highlightHTMLByRange(text string, start, end int) string {
	runes := []rune(text)
	if start < 0 || end <= start || start >= len(runes) {
		return html.EscapeString(text)
	}
	if end > len(runes) {
		end = len(runes)
	}
	before := html.EscapeString(string(runes[:start]))
	marked := "<mark>" + html.EscapeString(string(runes[start:end])) + "</mark>"
	after := html.EscapeString(string(runes[end:]))
	return before + marked + after
}

func highlightHTMLByRanges(text string, ranges []textRange) string {
	merged := clampAndMergeRanges([]rune(text), ranges)
	if len(merged) == 0 {
		return html.EscapeString(text)
	}
	runes := []rune(text)
	var b strings.Builder
	cursor := 0
	for _, item := range merged {
		if item.Start > cursor {
			b.WriteString(html.EscapeString(string(runes[cursor:item.Start])))
		}
		b.WriteString("<mark>")
		b.WriteString(html.EscapeString(string(runes[item.Start:item.End])))
		b.WriteString("</mark>")
		cursor = item.End
	}
	if cursor < len(runes) {
		b.WriteString(html.EscapeString(string(runes[cursor:])))
	}
	return b.String()
}

// runeIndex 在 haystack 中查找 needle 第一次出现的起始下标，未找到返回 -1。
func runeIndex(haystack, needle []rune) int {
	if len(needle) == 0 {
		return 0
	}
	if len(haystack) < len(needle) {
		return -1
	}
	for i := 0; i <= len(haystack)-len(needle); i++ {
		match := true
		for j := 0; j < len(needle); j++ {
			if haystack[i+j] != needle[j] {
				match = false
				break
			}
		}
		if match {
			return i
		}
	}
	return -1
}

func strPtr(value string) *string {
	return &value
}

func stringValue(value *string, fallback string) string {
	if value == nil || strings.TrimSpace(*value) == "" {
		return fallback
	}
	return *value
}

func intValue(value *int) int {
	if value == nil {
		return 0
	}
	return *value
}

func percent(value float64) string {
	return fmt.Sprintf("%.2f%%", value*100)
}

func stringFromSegment(segment map[string]any, key string) string {
	value, _ := segment[key].(string)
	return value
}

func floatFromSegment(segment map[string]any, key string) float64 {
	switch value := segment[key].(type) {
	case float64:
		return value
	case float32:
		return float64(value)
	case int:
		return float64(value)
	case int64:
		return float64(value)
	default:
		return 0
	}
}

func intFromSegment(segment map[string]any, key string) int {
	switch value := segment[key].(type) {
	case float64:
		return int(value)
	case float32:
		return int(value)
	case int:
		return value
	case int64:
		return int(value)
	default:
		return 0
	}
}

func rangesFromSegment(segment map[string]any, key string) []textRange {
	raw, ok := segment[key]
	if !ok {
		return nil
	}
	items, ok := raw.([]any)
	if !ok {
		return nil
	}
	ranges := make([]textRange, 0, len(items))
	for _, item := range items {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		start := intFromAny(m["start"])
		end := intFromAny(m["end"])
		if end > start {
			ranges = append(ranges, textRange{Start: start, End: end})
		}
	}
	return mergeTextRanges(ranges)
}

func rangesToSegment(ranges []textRange) []map[string]any {
	merged := mergeTextRanges(ranges)
	if len(merged) == 0 {
		return nil
	}
	out := make([]map[string]any, 0, len(merged))
	for _, item := range merged {
		out = append(out, map[string]any{
			"start": item.Start,
			"end":   item.End,
		})
	}
	return out
}

func intFromAny(value any) int {
	switch v := value.(type) {
	case float64:
		return int(v)
	case float32:
		return int(v)
	case int:
		return v
	case int64:
		return int(v)
	default:
		return 0
	}
}

func mergeTextRanges(ranges []textRange) []textRange {
	if len(ranges) == 0 {
		return nil
	}
	filtered := make([]textRange, 0, len(ranges))
	for _, item := range ranges {
		if item.End > item.Start {
			filtered = append(filtered, item)
		}
	}
	if len(filtered) == 0 {
		return nil
	}
	sort.Slice(filtered, func(i, j int) bool {
		if filtered[i].Start == filtered[j].Start {
			return filtered[i].End < filtered[j].End
		}
		return filtered[i].Start < filtered[j].Start
	})
	merged := make([]textRange, 0, len(filtered))
	current := filtered[0]
	for _, item := range filtered[1:] {
		if item.Start <= current.End {
			if item.End > current.End {
				current.End = item.End
			}
			continue
		}
		merged = append(merged, current)
		current = item
	}
	merged = append(merged, current)
	return merged
}

func clampAndMergeRanges(runes []rune, ranges []textRange) []textRange {
	if len(ranges) == 0 {
		return nil
	}
	clamped := make([]textRange, 0, len(ranges))
	for _, item := range ranges {
		start := item.Start
		end := item.End
		if start < 0 {
			start = 0
		}
		if end > len(runes) {
			end = len(runes)
		}
		if end > start {
			clamped = append(clamped, textRange{Start: start, End: end})
		}
	}
	return mergeTextRanges(clamped)
}

func utf8Len(value string) int {
	return len([]rune(value))
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func firstExcerpt(value string, limit int) string {
	value = documentparser.NormalizeText(value)
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}
	return string(runes[:limit])
}

func newUUIDSQL() string {
	return "lower(hex(randomblob(4))) || '-' || lower(hex(randomblob(2))) || '-4' || substr(lower(hex(randomblob(2))), 2) || '-' || " +
		"substr('89ab', abs(random()) % 4 + 1, 1) || substr(lower(hex(randomblob(2))), 2) || '-' || lower(hex(randomblob(6)))"
}

func longestCommonSubstringLength(a, b string) int {
	ar := []rune(a)
	br := []rune(b)
	if len(ar) == 0 || len(br) == 0 {
		return 0
	}
	if len(ar)*len(br) > maxLCSMatrixCells {
		return approximateCommonRunLength(ar, br)
	}
	dp := make([]int, len(br)+1)
	best := 0
	for i := 1; i <= len(ar); i++ {
		prev := 0
		for j := 1; j <= len(br); j++ {
			temp := dp[j]
			if ar[i-1] == br[j-1] {
				dp[j] = prev + 1
				if dp[j] > best {
					best = dp[j]
				}
			} else {
				dp[j] = 0
			}
			prev = temp
		}
	}
	return best
}

// extractMatchedText 返回 queryText 与 sourceText 的最长公共子串本体。
func extractMatchRegion(queryText, sourceText string) (string, int, int, int, int) {
	qr := []rune(queryText)
	sr := []rune(sourceText)
	if len(qr) == 0 || len(sr) == 0 {
		return "", -1, -1, -1, -1
	}
	if len(qr)*len(sr) > maxHighlightMatrixCells {
		return approximateMatchRegion(qr, sr)
	}
	dp := make([]int, len(sr)+1)
	bestLen := 0
	bestQueryEnd := 0
	bestSourceEnd := 0
	for i := 1; i <= len(qr); i++ {
		prev := 0
		for j := 1; j <= len(sr); j++ {
			temp := dp[j]
			if qr[i-1] == sr[j-1] {
				dp[j] = prev + 1
				if dp[j] > bestLen {
					bestLen = dp[j]
					bestQueryEnd = i
					bestSourceEnd = j
				}
			} else {
				dp[j] = 0
			}
			prev = temp
		}
	}
	if bestLen == 0 {
		return "", -1, -1, -1, -1
	}
	queryStart := bestQueryEnd - bestLen
	queryEnd := bestQueryEnd
	sourceStart := bestSourceEnd - bestLen
	sourceEnd := bestSourceEnd
	return string(qr[queryStart:queryEnd]), queryStart, queryEnd, sourceStart, sourceEnd
}

func approximateCommonRunLength(a, b []rune) int {
	bigrams := make(map[string]struct{}, len(b))
	for i := 0; i < len(b)-1; i++ {
		bigrams[string(b[i:i+2])] = struct{}{}
	}
	best := 0
	current := 0
	for i := 0; i < len(a)-1; i++ {
		if _, ok := bigrams[string(a[i:i+2])]; ok {
			current += 2
			if current > best {
				best = current
			}
			continue
		}
		current = 0
	}
	return best
}

func approximateMatchRegion(query, source []rune) (string, int, int, int, int) {
	sourceBigrams := make(map[string]struct{}, len(source))
	for i := 0; i < len(source)-1; i++ {
		sourceBigrams[string(source[i:i+2])] = struct{}{}
	}
	for i := 0; i < len(query)-1; i++ {
		if _, ok := sourceBigrams[string(query[i:i+2])]; ok {
			end := i + 20
			if end > len(query) {
				end = len(query)
			}
			matched := string(query[i:end])
			sourceIdx := runeIndex(source, []rune(matched))
			if sourceIdx < 0 {
				sourceIdx = 0
			}
			return matched, i, end, sourceIdx, sourceIdx + utf8Len(matched)
		}
	}
	end := 20
	if end > len(query) {
		end = len(query)
	}
	matched := string(query[:end])
	sourceIdx := runeIndex(source, []rune(matched))
	if sourceIdx < 0 {
		sourceIdx = 0
	}
	return matched, 0, end, sourceIdx, sourceIdx + utf8Len(matched)
}
