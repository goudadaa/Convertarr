package database

import (
	"sort"
	"strings"
	"time"

	"convertarr/internal/protocol"
)

// ReportFilter narrows performance report metrics by time range, node, and library.
type ReportFilter struct {
	Range     string
	NodeID    string
	LibraryID int64
}

// ResolutionBucket groups a video height into standard resolution tiers.
func ResolutionBucket(height int) string {
	switch {
	case height >= 1800:
		return "4K"
	case height >= 900:
		return "1080p"
	case height >= 600:
		return "720p"
	case height > 0:
		return "SD"
	default:
		return "Unknown"
	}
}

func normalizeReportRange(rng string) string {
	switch strings.ToLower(strings.TrimSpace(rng)) {
	case "24h", "7d", "30d", "all":
		return strings.ToLower(strings.TrimSpace(rng))
	default:
		return "30d"
	}
}

func cutoffForRange(rng string, now time.Time) *time.Time {
	switch normalizeReportRange(rng) {
	case "24h":
		t := now.Add(-24 * time.Hour)
		return &t
	case "7d":
		t := now.Add(-7 * 24 * time.Hour)
		return &t
	case "30d":
		t := now.Add(-30 * 24 * time.Hour)
		return &t
	default:
		return nil
	}
}

// RecordJobRun inserts a per-attempt telemetry row into job_runs.
func (r *Repository) RecordJobRun(rec protocol.JobRunRecord) error {
	if rec.Outcome == "" {
		rec.Outcome = "completed"
	}
	if rec.CompletedAt.IsZero() {
		rec.CompletedAt = time.Now().UTC()
	} else {
		rec.CompletedAt = rec.CompletedAt.UTC()
	}
	if rec.NodeName == "" && rec.NodeID != "" {
		if n, err := r.GetNode(rec.NodeID); err == nil && n != nil {
			rec.NodeName = n.Name
		}
	}

	_, err := r.db.Exec(`
		INSERT INTO job_runs (
			job_id, library_id, node_id, node_name, relative_path, encoder_used,
			source_codec, video_height, duration_sec, source_size_bytes, output_size_bytes,
			download_sec, encode_sec, upload_sec, avg_fps, outcome, reason, completed_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		rec.JobID, rec.LibraryID, rec.NodeID, rec.NodeName, rec.RelativePath, rec.EncoderUsed,
		rec.SourceCodec, rec.VideoHeight, rec.DurationSec, rec.SourceSizeBytes, rec.OutputSizeBytes,
		rec.DownloadSec, rec.EncodeSec, rec.UploadSec, rec.AvgFPS, rec.Outcome, rec.Reason, rec.CompletedAt,
	)
	return err
}

// ListReportRuns returns matching telemetry runs from job_runs merged with any legacy completed jobs
// lacking a job_runs entry.
func (r *Repository) ListReportRuns(filter ReportFilter) ([]protocol.JobRunRecord, error) {
	rng := normalizeReportRange(filter.Range)
	cutoff := cutoffForRange(rng, time.Now().UTC())

	rows, err := r.db.Query(`
		SELECT
			r.id, r.job_id, r.library_id, COALESCE(l.name, ''),
			r.node_id, COALESCE(NULLIF(n.name, ''), NULLIF(r.node_name, ''), r.node_id),
			r.relative_path, r.encoder_used, r.source_codec, r.video_height, r.duration_sec,
			r.source_size_bytes, r.output_size_bytes,
			r.download_sec, r.encode_sec, r.upload_sec, r.avg_fps,
			r.outcome, r.reason, r.completed_at
		FROM job_runs r
		LEFT JOIN libraries l ON l.id = r.library_id
		LEFT JOIN nodes n ON n.id = r.node_id

		UNION ALL

		SELECT
			0 AS id, j.id AS job_id, j.library_id, COALESCE(l.name, ''),
			j.assigned_node_id, COALESCE(NULLIF(n.name, ''), j.assigned_node_id),
			j.relative_path, j.encoder_used, j.source_codec, j.video_height, j.duration_sec,
			j.source_size_bytes, j.output_size_bytes,
			0.0 AS download_sec, 0.0 AS encode_sec, 0.0 AS upload_sec, 0.0 AS avg_fps,
			'completed' AS outcome, '' AS reason, COALESCE(j.completed_at, j.updated_at) AS completed_at
		FROM jobs j
		LEFT JOIN libraries l ON l.id = j.library_id
		LEFT JOIN nodes n ON n.id = j.assigned_node_id
		WHERE j.status = 'completed'
		  AND NOT EXISTS (
			  SELECT 1 FROM job_runs jr WHERE jr.job_id = j.id AND jr.outcome = 'completed'
		  )`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []protocol.JobRunRecord
	for rows.Next() {
		var rec protocol.JobRunRecord
		if err := rows.Scan(
			&rec.ID, &rec.JobID, &rec.LibraryID, &rec.LibraryName,
			&rec.NodeID, &rec.NodeName,
			&rec.RelativePath, &rec.EncoderUsed, &rec.SourceCodec, &rec.VideoHeight, &rec.DurationSec,
			&rec.SourceSizeBytes, &rec.OutputSizeBytes,
			&rec.DownloadSec, &rec.EncodeSec, &rec.UploadSec, &rec.AvgFPS,
			&rec.Outcome, &rec.Reason, &rec.CompletedAt,
		); err != nil {
			return nil, err
		}
		if cutoff != nil && rec.CompletedAt.Before(*cutoff) {
			continue
		}
		if filter.NodeID != "" && rec.NodeID != filter.NodeID {
			continue
		}
		if filter.LibraryID > 0 && rec.LibraryID != filter.LibraryID {
			continue
		}
		rec.ResolutionTier = ResolutionBucket(rec.VideoHeight)
		if rec.Outcome == "completed" && rec.SourceSizeBytes > 0 {
			rec.SavedBytes = rec.SourceSizeBytes - rec.OutputSizeBytes
			rec.SavingsPercent = (float64(rec.SavedBytes) / float64(rec.SourceSizeBytes)) * 100.0
		}
		if rec.EncodeSec > 0 && rec.DurationSec > 0 {
			rec.RealtimeSpeed = rec.DurationSec / rec.EncodeSec
		}
		if rec.NodeName == "" {
			rec.NodeName = rec.NodeID
		}
		out = append(out, rec)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	sort.Slice(out, func(i, j int) bool {
		if !out[i].CompletedAt.Equal(out[j].CompletedAt) {
			return out[i].CompletedAt.After(out[j].CompletedAt)
		}
		if out[i].ID != out[j].ID {
			return out[i].ID > out[j].ID
		}
		return out[i].JobID > out[j].JobID
	})
	if out == nil {
		out = []protocol.JobRunRecord{}
	}
	return out, nil
}

// GetPerformanceReport aggregates per-node scoreboards, encoder x resolution matrices,
// daily timelines, and recent runs for the Reports view.
func (r *Repository) GetPerformanceReport(filter ReportFilter) (*protocol.PerformanceReport, error) {
	rng := normalizeReportRange(filter.Range)
	runs, err := r.ListReportRuns(filter)
	if err != nil {
		return nil, err
	}

	nodeMeta := map[string]protocol.Node{}
	if registered, err := r.ListNodes(); err == nil {
		for _, n := range registered {
			nodeMeta[n.ID] = n
		}
	}

	report := &protocol.PerformanceReport{
		Range:      rng,
		NodeID:     filter.NodeID,
		LibraryID:  filter.LibraryID,
		Nodes:      []protocol.NodePerformanceRow{},
		Encoders:   []protocol.EncoderResolutionRow{},
		Daily:      []protocol.DailyThroughputPoint{},
		RecentRuns: runs,
	}
	if len(report.RecentRuns) > 50 {
		report.RecentRuns = report.RecentRuns[:50]
	}

	type nodeAccum struct {
		row           protocol.NodePerformanceRow
		timedMediaSec float64
		fpsWeightSum  float64
		fpsWeightDur  float64
		fpsSimpleSum  float64
		fpsSimpleCnt  int
	}
	nodeMap := map[string]*nodeAccum{}

	type encKey struct {
		encoder string
		res     string
	}
	type encAccum struct {
		row           protocol.EncoderResolutionRow
		sourceBytes   int64
		outputBytes   int64
		timedMediaSec float64
		totalEncSec   float64
		fpsWeightSum  float64
		fpsWeightDur  float64
		fpsSimpleSum  float64
		fpsSimpleCnt  int
	}
	encMap := map[encKey]*encAccum{}

	dailyMap := map[string]*protocol.DailyThroughputPoint{}

	var (
		sumTimedMediaSec float64
		sumFPSWeight     float64
		sumFPSDur        float64
		sumFPSSimple     float64
		sumFPSSimpleCnt  int
	)

	for _, run := range runs {
		nodeKey := run.NodeID
		if nodeKey == "" {
			nodeKey = "unassigned"
		}
		na, ok := nodeMap[nodeKey]
		if !ok {
			meta := nodeMeta[nodeKey]
			name := meta.Name
			if name == "" {
				name = run.NodeName
			}
			if name == "" {
				name = nodeKey
			}
			na = &nodeAccum{
				row: protocol.NodePerformanceRow{
					NodeID:   nodeKey,
					NodeName: name,
					OS:       meta.OS,
					Arch:     meta.Arch,
					Status:   meta.Status,
				},
			}
			nodeMap[nodeKey] = na
		}

		dayKey := run.CompletedAt.UTC().Format("2006-01-02")
		dp, ok := dailyMap[dayKey]
		if !ok {
			dp = &protocol.DailyThroughputPoint{Date: dayKey}
			dailyMap[dayKey] = dp
		}

		switch run.Outcome {
		case "completed":
			report.Summary.CompletedCount++
			report.Summary.TotalSourceBytes += run.SourceSizeBytes
			report.Summary.TotalOutputBytes += run.OutputSizeBytes
			report.Summary.TotalSavedBytes += run.SavedBytes
			report.Summary.TotalMediaSec += run.DurationSec
			report.Summary.TotalDownloadSec += run.DownloadSec
			report.Summary.TotalEncodeSec += run.EncodeSec
			report.Summary.TotalUploadSec += run.UploadSec

			na.row.CompletedCount++
			na.row.TotalSourceBytes += run.SourceSizeBytes
			na.row.TotalOutputBytes += run.OutputSizeBytes
			na.row.TotalSavedBytes += run.SavedBytes
			na.row.TotalMediaSec += run.DurationSec
			na.row.TotalDownloadSec += run.DownloadSec
			na.row.TotalEncodeSec += run.EncodeSec
			na.row.TotalUploadSec += run.UploadSec

			if run.EncodeSec > 0 {
				na.row.TimedJobCount++
				if run.DurationSec > 0 {
					na.timedMediaSec += run.DurationSec
					sumTimedMediaSec += run.DurationSec
				}
			}
			if run.AvgFPS > 0 {
				if run.EncodeSec > 0 {
					na.fpsWeightSum += run.AvgFPS * run.EncodeSec
					na.fpsWeightDur += run.EncodeSec
					sumFPSWeight += run.AvgFPS * run.EncodeSec
					sumFPSDur += run.EncodeSec
				} else {
					na.fpsSimpleSum += run.AvgFPS
					na.fpsSimpleCnt++
					sumFPSSimple += run.AvgFPS
					sumFPSSimpleCnt++
				}
			}

			encName := run.EncoderUsed
			if encName == "" {
				encName = "unknown"
			}
			ek := encKey{encoder: encName, res: run.ResolutionTier}
			ea, ok := encMap[ek]
			if !ok {
				ea = &encAccum{
					row: protocol.EncoderResolutionRow{
						Encoder:        encName,
						ResolutionTier: run.ResolutionTier,
					},
				}
				encMap[ek] = ea
			}
			ea.row.CompletedCount++
			ea.sourceBytes += run.SourceSizeBytes
			ea.outputBytes += run.OutputSizeBytes
			ea.row.TotalSavedBytes += run.SavedBytes
			if run.EncodeSec > 0 {
				ea.row.TimedJobCount++
				ea.totalEncSec += run.EncodeSec
				if run.DurationSec > 0 {
					ea.timedMediaSec += run.DurationSec
				}
			}
			if run.AvgFPS > 0 {
				if run.EncodeSec > 0 {
					ea.fpsWeightSum += run.AvgFPS * run.EncodeSec
					ea.fpsWeightDur += run.EncodeSec
				} else {
					ea.fpsSimpleSum += run.AvgFPS
					ea.fpsSimpleCnt++
				}
			}

			dp.CompletedCount++
			dp.SourceBytes += run.SourceSizeBytes
			dp.OutputBytes += run.OutputSizeBytes
			dp.SavedBytes += run.SavedBytes

		case "skipped":
			report.Summary.SkippedCount++
			na.row.SkippedCount++

		case "failed":
			report.Summary.FailedCount++
			na.row.FailedCount++
			dp.FailedCount++
		}
	}

	if report.Summary.TotalSourceBytes > 0 {
		report.Summary.AvgSavingsPercent = (float64(report.Summary.TotalSavedBytes) / float64(report.Summary.TotalSourceBytes)) * 100.0
	}
	if denom := report.Summary.CompletedCount + report.Summary.FailedCount; denom > 0 {
		report.Summary.FailureRatePercent = (float64(report.Summary.FailedCount) / float64(denom)) * 100.0
	}
	if report.Summary.TotalEncodeSec > 0 && sumTimedMediaSec > 0 {
		report.Summary.AvgRealtimeSpeed = sumTimedMediaSec / report.Summary.TotalEncodeSec
	}
	if sumFPSDur > 0 {
		report.Summary.WeightedAvgFPS = sumFPSWeight / sumFPSDur
	} else if sumFPSSimpleCnt > 0 {
		report.Summary.WeightedAvgFPS = sumFPSSimple / float64(sumFPSSimpleCnt)
	}

	for _, na := range nodeMap {
		row := na.row
		if row.TotalSourceBytes > 0 {
			row.AvgSavingsPercent = (float64(row.TotalSavedBytes) / float64(row.TotalSourceBytes)) * 100.0
		}
		if denom := row.CompletedCount + row.FailedCount; denom > 0 {
			row.FailureRatePercent = (float64(row.FailedCount) / float64(denom)) * 100.0
		}
		if row.TimedJobCount > 0 {
			row.AvgDownloadSec = row.TotalDownloadSec / float64(row.TimedJobCount)
			row.AvgEncodeSec = row.TotalEncodeSec / float64(row.TimedJobCount)
			row.AvgUploadSec = row.TotalUploadSec / float64(row.TimedJobCount)
		}
		if row.TotalEncodeSec > 0 && na.timedMediaSec > 0 {
			row.RealtimeSpeed = na.timedMediaSec / row.TotalEncodeSec
		}
		if na.fpsWeightDur > 0 {
			row.AvgFPS = na.fpsWeightSum / na.fpsWeightDur
		} else if na.fpsSimpleCnt > 0 {
			row.AvgFPS = na.fpsSimpleSum / float64(na.fpsSimpleCnt)
		}
		report.Nodes = append(report.Nodes, row)
	}
	sort.Slice(report.Nodes, func(i, j int) bool {
		if report.Nodes[i].CompletedCount != report.Nodes[j].CompletedCount {
			return report.Nodes[i].CompletedCount > report.Nodes[j].CompletedCount
		}
		if report.Nodes[i].TotalSavedBytes != report.Nodes[j].TotalSavedBytes {
			return report.Nodes[i].TotalSavedBytes > report.Nodes[j].TotalSavedBytes
		}
		return report.Nodes[i].NodeName < report.Nodes[j].NodeName
	})

	for _, ea := range encMap {
		row := ea.row
		if ea.sourceBytes > 0 {
			row.AvgSavingsPercent = (float64(row.TotalSavedBytes) / float64(ea.sourceBytes)) * 100.0
		}
		if row.TimedJobCount > 0 {
			row.AvgEncodeSec = ea.totalEncSec / float64(row.TimedJobCount)
		}
		if ea.totalEncSec > 0 && ea.timedMediaSec > 0 {
			row.RealtimeSpeed = ea.timedMediaSec / ea.totalEncSec
		}
		if ea.fpsWeightDur > 0 {
			row.AvgFPS = ea.fpsWeightSum / ea.fpsWeightDur
		} else if ea.fpsSimpleCnt > 0 {
			row.AvgFPS = ea.fpsSimpleSum / float64(ea.fpsSimpleCnt)
		}
		report.Encoders = append(report.Encoders, row)
	}
	sort.Slice(report.Encoders, func(i, j int) bool {
		if report.Encoders[i].CompletedCount != report.Encoders[j].CompletedCount {
			return report.Encoders[i].CompletedCount > report.Encoders[j].CompletedCount
		}
		if report.Encoders[i].Encoder != report.Encoders[j].Encoder {
			return report.Encoders[i].Encoder < report.Encoders[j].Encoder
		}
		return report.Encoders[i].ResolutionTier < report.Encoders[j].ResolutionTier
	})

	for _, dp := range dailyMap {
		report.Daily = append(report.Daily, *dp)
	}
	sort.Slice(report.Daily, func(i, j int) bool {
		return report.Daily[i].Date < report.Daily[j].Date
	})

	return report, nil
}
