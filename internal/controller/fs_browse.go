package controller

import (
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
)

type FSEntry struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

type BrowseFSResponse struct {
	CurrentPath string    `json:"current_path"`
	ParentPath  string    `json:"parent_path"`
	IsRoot      bool      `json:"is_root"`
	Entries     []FSEntry `json:"entries"`
}

func (s *Server) handleBrowseFS(w http.ResponseWriter, r *http.Request) {
	rawPath := strings.TrimSpace(r.URL.Query().Get("path"))

	if rawPath == "" {
		if runtime.GOOS == "windows" {
			var drives []FSEntry
			for c := 'A'; c <= 'Z'; c++ {
				root := string(c) + `:\`
				if info, err := os.Stat(root); err == nil && info.IsDir() {
					drives = append(drives, FSEntry{
						Name: string(c) + ":",
						Path: root,
					})
				}
			}
			if drives == nil {
				drives = []FSEntry{}
			}
			writeJSON(w, http.StatusOK, BrowseFSResponse{
				CurrentPath: "",
				ParentPath:  "",
				IsRoot:      true,
				Entries:     drives,
			})
			return
		}
		rawPath = "/"
	}

	if runtime.GOOS == "windows" && len(rawPath) == 2 && rawPath[1] == ':' {
		rawPath += `\`
	}
	clean := filepath.Clean(rawPath)

	dirEntries, err := os.ReadDir(clean)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "cannot read directory: "+err.Error())
		return
	}

	var entries []FSEntry
	for _, d := range dirEntries {
		name := d.Name()
		if strings.HasPrefix(name, ".") || strings.EqualFold(name, "$RECYCLE.BIN") || strings.EqualFold(name, "System Volume Information") {
			continue
		}
		isDir := d.IsDir()
		if !isDir && d.Type()&os.ModeSymlink != 0 {
			if st, err := os.Stat(filepath.Join(clean, name)); err == nil && st.IsDir() {
				isDir = true
			}
		}
		if !isDir {
			continue
		}
		entries = append(entries, FSEntry{
			Name: name,
			Path: filepath.Join(clean, name),
		})
	}

	sort.Slice(entries, func(i, j int) bool {
		return strings.ToLower(entries[i].Name) < strings.ToLower(entries[j].Name)
	})
	if entries == nil {
		entries = []FSEntry{}
	}

	parent := filepath.Dir(clean)
	isRoot := false
	if parent == clean {
		isRoot = true
		if runtime.GOOS == "windows" {
			parent = ""
		} else {
			parent = ""
		}
	}

	writeJSON(w, http.StatusOK, BrowseFSResponse{
		CurrentPath: clean,
		ParentPath:  parent,
		IsRoot:      isRoot,
		Entries:     entries,
	})
}
