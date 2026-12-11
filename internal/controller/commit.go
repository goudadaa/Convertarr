package controller

import (
	"fmt"
	"io"
	"os"
	"path/filepath"

	"convertarr/internal/protocol"
	"convertarr/internal/scanner"
)

type CommitResult struct {
	OutputSizeBytes   int64
	OutputRelPath     string
	OutputMtime       int64
	FinalAbsolutePath string
}

// CommitTranscode streams the uploaded MKV result to a temp file next to its final target
// and atomically commits it according to the library's OutputMode (overwrite, mirror, archive).
func CommitTranscode(
	job *protocol.Job,
	lib *protocol.Library,
	body io.Reader,
	expectedSize int64,
) (*CommitResult, error) {
	outputRelPath := job.OutputRelativePath
	if outputRelPath == "" {
		outputRelPath = scanner.ReplaceExtWithMKV(job.RelativePath)
	}

	sourceFullPath := filepath.Join(lib.SourcePath, filepath.FromSlash(job.RelativePath))
	var finalPath string

	switch lib.OutputMode {
	case protocol.OutputModeMirror:
		if lib.DestinationPath == "" {
			return nil, fmt.Errorf("mirror mode requires destination_path")
		}
		finalPath = filepath.Join(lib.DestinationPath, filepath.FromSlash(outputRelPath))
	case protocol.OutputModeArchive:
		if lib.ArchivePath == "" {
			return nil, fmt.Errorf("archive mode requires archive_path")
		}
		finalPath = filepath.Join(lib.SourcePath, filepath.FromSlash(outputRelPath))
	case protocol.OutputModeOverwrite, "":
		finalPath = filepath.Join(lib.SourcePath, filepath.FromSlash(outputRelPath))
	default:
		return nil, fmt.Errorf("unsupported output_mode: %q", lib.OutputMode)
	}

	targetDir := filepath.Dir(finalPath)
	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		return nil, fmt.Errorf("create target dir: %w", err)
	}

	tempPath := filepath.Join(targetDir, fmt.Sprintf(".%s.%d.convertarr.tmp", filepath.Base(finalPath), job.ID))
	_ = os.Remove(tempPath)

	outFile, err := os.OpenFile(tempPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return nil, fmt.Errorf("create temp output file: %w", err)
	}

	cleanupTemp := func() {
		_ = outFile.Close()
		_ = os.Remove(tempPath)
	}

	written, copyErr := io.Copy(outFile, body)
	if copyErr != nil {
		cleanupTemp()
		return nil, fmt.Errorf("stream upload: %w", copyErr)
	}
	if err := outFile.Sync(); err != nil {
		cleanupTemp()
		return nil, fmt.Errorf("sync temp output: %w", err)
	}
	if err := outFile.Close(); err != nil {
		_ = os.Remove(tempPath)
		return nil, fmt.Errorf("close temp output: %w", err)
	}

	if written == 0 {
		_ = os.Remove(tempPath)
		return nil, fmt.Errorf("uploaded output is empty")
	}
	if expectedSize > 0 && written != expectedSize {
		_ = os.Remove(tempPath)
		return nil, fmt.Errorf("uploaded size mismatch: got %d, expected %d", written, expectedSize)
	}

	switch lib.OutputMode {
	case protocol.OutputModeMirror:
		if err := replaceFile(tempPath, finalPath); err != nil {
			_ = os.Remove(tempPath)
			return nil, fmt.Errorf("commit mirror output: %w", err)
		}

	case protocol.OutputModeArchive:
		archiveTarget := filepath.Join(lib.ArchivePath, filepath.FromSlash(job.RelativePath))
		if err := os.MkdirAll(filepath.Dir(archiveTarget), 0o755); err != nil {
			_ = os.Remove(tempPath)
			return nil, fmt.Errorf("create archive dir: %w", err)
		}
		if _, err := os.Stat(sourceFullPath); err == nil {
			if err := moveFile(sourceFullPath, archiveTarget); err != nil {
				_ = os.Remove(tempPath)
				return nil, fmt.Errorf("archive original file: %w", err)
			}
		}
		if err := replaceFile(tempPath, finalPath); err != nil {
			_ = os.Remove(tempPath)
			return nil, fmt.Errorf("commit archive output: %w", err)
		}

	default: // overwrite
		if err := replaceFile(tempPath, finalPath); err != nil {
			_ = os.Remove(tempPath)
			return nil, fmt.Errorf("commit overwrite output: %w", err)
		}
		// If container extension changed (e.g. .mp4 -> .mkv), remove the original file.
		if filepath.Clean(sourceFullPath) != filepath.Clean(finalPath) {
			_ = os.Remove(sourceFullPath)
		}
	}

	st, err := os.Stat(finalPath)
	if err != nil {
		return nil, fmt.Errorf("stat committed output: %w", err)
	}

	return &CommitResult{
		OutputSizeBytes:   written,
		OutputRelPath:     outputRelPath,
		OutputMtime:       st.ModTime().Unix(),
		FinalAbsolutePath: finalPath,
	}, nil
}

func replaceFile(srcTemp, dst string) error {
	if err := os.Rename(srcTemp, dst); err == nil {
		return nil
	}
	// On Windows, os.Rename fails if dst exists on older setups or across odd FS layers.
	_ = os.Remove(dst)
	return os.Rename(srcTemp, dst)
}

func moveFile(src, dst string) error {
	if err := os.Rename(src, dst); err == nil {
		return nil
	}
	// Cross-device fallback: copy -> sync -> verify size -> remove original.
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	srcStat, err := in.Stat()
	if err != nil {
		return err
	}

	tmpDst := dst + ".convertarr.tmp"
	out, err := os.OpenFile(tmpDst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, srcStat.Mode())
	if err != nil {
		return err
	}
	n, err := io.Copy(out, in)
	if err != nil {
		out.Close()
		_ = os.Remove(tmpDst)
		return err
	}
	if err := out.Sync(); err != nil {
		out.Close()
		_ = os.Remove(tmpDst)
		return err
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(tmpDst)
		return err
	}
	if n != srcStat.Size() {
		_ = os.Remove(tmpDst)
		return fmt.Errorf("cross-device move size mismatch: copied %d, expected %d", n, srcStat.Size())
	}
	if err := replaceFile(tmpDst, dst); err != nil {
		_ = os.Remove(tmpDst)
		return err
	}
	return os.Remove(src)
}
