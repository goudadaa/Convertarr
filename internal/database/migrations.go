package database

import (
	"database/sql"
	"fmt"
	"strings"
)

func migrate(db *sql.DB) error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS settings (
			key TEXT PRIMARY KEY,
			value TEXT NOT NULL
		);`,
		`CREATE TABLE IF NOT EXISTS libraries (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			name TEXT NOT NULL,
			source_path TEXT NOT NULL,
			output_mode TEXT NOT NULL DEFAULT 'overwrite',
			destination_path TEXT NOT NULL DEFAULT '',
			archive_path TEXT NOT NULL DEFAULT '',
			target_codec TEXT NOT NULL DEFAULT 'hevc',
			priority TEXT NOT NULL DEFAULT 'normal',
			max_output_height INTEGER NOT NULL DEFAULT 0,
			crop_black_bars INTEGER NOT NULL DEFAULT 0,
			skip_if_already_hevc INTEGER NOT NULL DEFAULT 1,
			min_bitrate_kbps INTEGER NOT NULL DEFAULT 0,
			min_file_size_mb INTEGER NOT NULL DEFAULT 0,
			min_savings_percent REAL NOT NULL DEFAULT 10.0,
			quality_tier TEXT NOT NULL DEFAULT 'balanced',
			custom_quality INTEGER NOT NULL DEFAULT 24,
			custom_speed INTEGER NOT NULL DEFAULT 3,
			keep_languages TEXT NOT NULL DEFAULT '["eng","und"]',
			keep_default_audio INTEGER NOT NULL DEFAULT 1,
			keep_forced_subs INTEGER NOT NULL DEFAULT 1,
			audio_mode TEXT NOT NULL DEFAULT 'copy',
			audio_codec TEXT NOT NULL DEFAULT 'eac3',
			audio_downmix_stereo INTEGER NOT NULL DEFAULT 0,
			cleanup_existing_codec INTEGER NOT NULL DEFAULT 0,
			extra_ffmpeg_args TEXT NOT NULL DEFAULT '',
			allowed_node_ids TEXT NOT NULL DEFAULT '[]',
			enabled INTEGER NOT NULL DEFAULT 1,
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
		);`,
		`CREATE TABLE IF NOT EXISTS nodes (
			id TEXT PRIMARY KEY,
			name TEXT NOT NULL,
			os TEXT NOT NULL DEFAULT '',
			arch TEXT NOT NULL DEFAULT '',
			capabilities_json TEXT NOT NULL,
			courtesy_rules_json TEXT NOT NULL,
			path_mappings_json TEXT NOT NULL DEFAULT '[]',
			routing_rules_json TEXT NOT NULL DEFAULT '{}',
			status TEXT NOT NULL DEFAULT 'online',
			pause_reason TEXT NOT NULL DEFAULT '',
			last_heartbeat DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
		);`,
		`CREATE TABLE IF NOT EXISTS jobs (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			library_id INTEGER NOT NULL REFERENCES libraries(id) ON DELETE CASCADE,
			relative_path TEXT NOT NULL,
			output_relative_path TEXT NOT NULL DEFAULT '',
			source_size_bytes INTEGER NOT NULL DEFAULT 0,
			source_mtime INTEGER NOT NULL DEFAULT 0,
			output_mtime INTEGER NOT NULL DEFAULT 0,
			source_codec TEXT NOT NULL DEFAULT '',
			source_bitrate_kbps INTEGER NOT NULL DEFAULT 0,
			video_height INTEGER NOT NULL DEFAULT 0,
			duration_sec REAL NOT NULL DEFAULT 0,
			stream_map_json TEXT NOT NULL DEFAULT '{}',
			status TEXT NOT NULL DEFAULT 'pending',
			skip_reason TEXT NOT NULL DEFAULT '',
			force_encode INTEGER NOT NULL DEFAULT 0,
			assigned_node_id TEXT NOT NULL DEFAULT '',
			output_size_bytes INTEGER NOT NULL DEFAULT 0,
			encoder_used TEXT NOT NULL DEFAULT '',
			progress_percent REAL NOT NULL DEFAULT 0,
			fps REAL NOT NULL DEFAULT 0,
			eta_sec INTEGER NOT NULL DEFAULT 0,
			retry_count INTEGER NOT NULL DEFAULT 0,
			error_message TEXT NOT NULL DEFAULT '',
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			completed_at DATETIME,
			UNIQUE(library_id, relative_path)
		);`,
		`CREATE INDEX IF NOT EXISTS idx_jobs_status_created ON jobs(status, created_at, id);`,
		`CREATE INDEX IF NOT EXISTS idx_jobs_assigned_node ON jobs(assigned_node_id);`,
		`CREATE INDEX IF NOT EXISTS idx_jobs_library ON jobs(library_id);`,
		`CREATE TABLE IF NOT EXISTS job_runs (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			job_id INTEGER NOT NULL DEFAULT 0,
			library_id INTEGER NOT NULL DEFAULT 0,
			node_id TEXT NOT NULL DEFAULT '',
			node_name TEXT NOT NULL DEFAULT '',
			relative_path TEXT NOT NULL DEFAULT '',
			encoder_used TEXT NOT NULL DEFAULT '',
			source_codec TEXT NOT NULL DEFAULT '',
			video_height INTEGER NOT NULL DEFAULT 0,
			duration_sec REAL NOT NULL DEFAULT 0,
			source_size_bytes INTEGER NOT NULL DEFAULT 0,
			output_size_bytes INTEGER NOT NULL DEFAULT 0,
			download_sec REAL NOT NULL DEFAULT 0,
			encode_sec REAL NOT NULL DEFAULT 0,
			upload_sec REAL NOT NULL DEFAULT 0,
			avg_fps REAL NOT NULL DEFAULT 0,
			outcome TEXT NOT NULL DEFAULT 'completed',
			reason TEXT NOT NULL DEFAULT '',
			completed_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
		);`,
		`CREATE INDEX IF NOT EXISTS idx_job_runs_completed ON job_runs(completed_at DESC, node_id, library_id);`,
		`CREATE INDEX IF NOT EXISTS idx_job_runs_job_id ON job_runs(job_id);`,
	}

	for _, stmt := range stmts {
		if _, err := db.Exec(stmt); err != nil {
			return err
		}
	}

	additions := []struct {
		table string
		col   string
		ddl   string
	}{
		{"libraries", "target_codec", `target_codec TEXT NOT NULL DEFAULT 'hevc'`},
		{"libraries", "priority", `priority TEXT NOT NULL DEFAULT 'normal'`},
		{"libraries", "max_output_height", `max_output_height INTEGER NOT NULL DEFAULT 0`},
		{"libraries", "crop_black_bars", `crop_black_bars INTEGER NOT NULL DEFAULT 0`},
		{"libraries", "min_file_size_mb", `min_file_size_mb INTEGER NOT NULL DEFAULT 0`},
		{"libraries", "custom_quality", `custom_quality INTEGER NOT NULL DEFAULT 24`},
		{"libraries", "custom_speed", `custom_speed INTEGER NOT NULL DEFAULT 3`},
		{"libraries", "audio_mode", `audio_mode TEXT NOT NULL DEFAULT 'copy'`},
		{"libraries", "audio_codec", `audio_codec TEXT NOT NULL DEFAULT 'eac3'`},
		{"libraries", "audio_downmix_stereo", `audio_downmix_stereo INTEGER NOT NULL DEFAULT 0`},
		{"libraries", "cleanup_existing_codec", `cleanup_existing_codec INTEGER NOT NULL DEFAULT 0`},
		{"libraries", "allowed_node_ids", `allowed_node_ids TEXT NOT NULL DEFAULT '[]'`},
		{"nodes", "routing_rules_json", `routing_rules_json TEXT NOT NULL DEFAULT '{}'`},
		{"jobs", "video_height", `video_height INTEGER NOT NULL DEFAULT 0`},
	}
	for _, add := range additions {
		if err := addColumnIfMissing(db, add.table, add.col, add.ddl); err != nil {
			return err
		}
	}
	return nil
}

func addColumnIfMissing(db *sql.DB, table, col, ddl string) error {
	rows, err := db.Query(fmt.Sprintf(`PRAGMA table_info(%s)`, table))
	if err != nil {
		return err
	}
	defer rows.Close()

	for rows.Next() {
		var (
			cid       int
			name      string
			ctype     string
			notnull   int
			dfltValue sql.NullString
			pk        int
		)
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dfltValue, &pk); err != nil {
			return err
		}
		if strings.EqualFold(name, col) {
			return nil
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	_, err = db.Exec(fmt.Sprintf(`ALTER TABLE %s ADD COLUMN %s`, table, ddl))
	return err
}
