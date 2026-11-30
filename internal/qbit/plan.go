package qbit

import (
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"
)

// Job is one served torrent to rename.
type Job struct {
	ReleaseID int64
	Infohash  string
	Title     string // the served title; the display name, and the video's name; empty to rename nothing
	// Files is false when only the display name may change (a season pack).
	Files bool
}

var (
	videoExts = []string{".mkv", ".mp4", ".avi", ".m4v", ".mov", ".ts", ".m2ts", ".mpg", ".mpeg", ".wmv", ".webm", ".flv", ".divx", ".ogm"}
	sampleRE  = regexp.MustCompile(`(?i)(^|[^a-z0-9])sample([^a-z0-9]|$)`)
)

func isVideo(p string) bool {
	return slices.Contains(videoExts, strings.ToLower(path.Ext(p))) && !sampleRE.MatchString(p)
}

// plan returns the path each file should have, by file index, or nil when no file should move.
//
// A torrent with exactly one video is moved whole under a folder named after the release. The
// uploader's folder must go because Sonarr rejects a file whose episode differs from its folder's, and
// the folder must be the release's own because qBittorrent lets two torrents use one path. The video
// takes the served title, and files named after it (subtitles) follow.
func plan(files []string, j Job) []string {
	if !j.Files || j.Title == "" {
		return nil
	}
	video := -1
	for i, f := range files {
		if isVideo(f) {
			if video >= 0 {
				return nil
			}
			video = i
		}
	}
	if video < 0 {
		return nil
	}
	root := commonRoot(files)
	ext := path.Ext(files[video])
	stem := strings.TrimSuffix(files[video], ext)
	dir := fmt.Sprintf("r2t-%d/", j.ReleaseID)
	out := make([]string, len(files))
	seen := map[string]bool{}
	for i, f := range files {
		switch rest, ok := strings.CutPrefix(f, stem+"."); {
		case i == video:
			out[i] = dir + j.Title + ext
		case ok && !strings.Contains(rest, "/"):
			out[i] = dir + j.Title + "." + rest
		default:
			out[i] = dir + strings.TrimPrefix(f, root)
		}
		if key := strings.ToLower(out[i]); seen[key] {
			return nil
		} else {
			seen[key] = true
		}
	}
	return out
}

// commonRoot returns the folder, with its slash, that every file is under, or "".
func commonRoot(files []string) string {
	first, _, ok := strings.Cut(files[0], "/")
	if !ok {
		return ""
	}
	for _, f := range files {
		if !strings.HasPrefix(f, first+"/") {
			return ""
		}
	}
	return first + "/"
}
