// Package importer loads backfill files (JSONL or CSV) into the store and exports releases for
// re-checking. It never sends a request to the tracker: it reads a file and writes to SQLite.
package importer

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/rknightion/rss2torznab/internal/adapter"
	"github.com/rknightion/rss2torznab/internal/catalogue"
	"github.com/rknightion/rss2torznab/internal/config"
	"github.com/rknightion/rss2torznab/internal/model"
	"github.com/rknightion/rss2torznab/internal/store"
)

// DefaultBatchSize is the number of rows applied and checkpointed together.
const DefaultBatchSize = 1000

var reInfohash = regexp.MustCompile(`^[0-9a-f]{40}$`)

// Options tune one import.
type Options struct {
	Format    string // "jsonl" or "csv"; empty means by file extension
	BatchSize int    // rows per batch; 0 means DefaultBatchSize
}

// Result reports one import. New, Duplicate and Rejected are cumulative over a resumed run;
// Filled counts the existing rows this invocation filled in (it is part of Duplicate).
type Result struct {
	SHA256      string
	RejectsPath string
	New         int
	Duplicate   int // rows already stored, including those that only had empty fields filled in
	Filled      int
	Rejected    int
	Lines       int // last line of the file that was consumed
	ResumedFrom int // line the checkpoint resumed after, 0 for a fresh run
}

// Importer applies backfill files to a store.
type Importer struct {
	st         *store.Store
	keys       store.KeysFunc
	baseURL    string
	catByName  map[string]config.Category
	catByLower map[string]config.Category
	catByID    map[int]config.Category
	now        func() time.Time
	afterBatch func(batch int) error // test hook, called after each batch is checkpointed
}

// New builds an Importer with the site's base URL and category mappings.
func New(st *store.Store, keys store.KeysFunc, site config.Site) *Importer {
	im := &Importer{st: st, keys: keys, baseURL: site.BaseURL, now: time.Now,
		catByName: map[string]config.Category{}, catByLower: map[string]config.Category{}, catByID: map[int]config.Category{}}
	for _, c := range site.Categories {
		im.catByName[c.Name] = c
		im.catByLower[strings.ToLower(c.Name)] = c
		im.catByID[c.ID] = c
	}
	return im
}

// rowError is a problem with one row. The import goes on without it.
type rowError struct{ msg string }

func (e *rowError) Error() string { return e.msg }

func rowErrf(format string, a ...any) error { return &rowError{fmt.Sprintf(format, a...)} }

// row is one record: its line and its fields by name, or the reason it cannot be read.
type row struct {
	line   int
	fields map[string]string
	err    error
}

// reader yields rows after skipLine. It returns io.EOF at the end of the file.
type reader interface{ next() (row, error) }

func resolveFormat(format, path string) (string, error) {
	switch strings.ToLower(format) {
	case "jsonl", "csv":
		return strings.ToLower(format), nil
	case "":
		switch strings.ToLower(filepath.Ext(path)) {
		case ".jsonl", ".ndjson":
			return "jsonl", nil
		case ".csv":
			return "csv", nil
		}
		return "", fmt.Errorf("cannot tell the format of %q: use --format jsonl or --format csv", path)
	}
	return "", fmt.Errorf("unknown format %q: want jsonl or csv", format)
}

func hashFile(path string) (string, error) {
	f, err := os.Open(path) // #nosec G304 -- the operator names the import file
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// skipBOM drops a UTF-8 byte order mark, which spreadsheets add.
func skipBOM(br *bufio.Reader) {
	if b, err := br.Peek(3); err == nil && bytes.Equal(b, []byte{0xEF, 0xBB, 0xBF}) {
		_, _ = br.Discard(3)
	}
}

type jsonlReader struct {
	br       *bufio.Reader
	line     int
	skipLine int
}

func (r *jsonlReader) next() (row, error) {
	for {
		text, err := r.br.ReadString('\n')
		if text == "" && err != nil {
			return row{}, err
		}
		r.line++
		if r.line <= r.skipLine || strings.TrimSpace(text) == "" {
			continue
		}
		return row{line: r.line, fields: nil, err: nil}.with(parseJSONLine(text)), nil
	}
}

func (r row) with(fields map[string]string, err error) row {
	r.fields, r.err = fields, err
	return r
}

// knownFields are the names a row may carry; any other property is ignored.
var knownFields = map[string]bool{
	"torrent_id": true, "title": true, "published_at": true, "type": true, "size_bytes": true, "size": true,
	"category": true, "uploader": true, "info_url": true, "tvdb_id": true, "tmdb_id": true, "tmdb_kind": true,
	"infohash": true, "internal": true, "seeders": true, "leechers": true, "completed": true, "observed_at": true,
}

func parseJSONLine(text string) (map[string]string, error) {
	dec := json.NewDecoder(strings.NewReader(text))
	dec.UseNumber()
	var obj map[string]any
	if err := dec.Decode(&obj); err != nil {
		return nil, rowErrf("invalid json: %v", err)
	}
	if obj == nil {
		return nil, rowErrf("invalid json: want an object")
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, rowErrf("invalid json: text after the object")
	}
	out := make(map[string]string, len(obj))
	for k, v := range obj {
		if !knownFields[k] {
			continue // unknown fields are ignored, whatever their type
		}
		if k == "internal" {
			switch x := v.(type) {
			case bool:
				out[k] = strconv.FormatBool(x)
			case string:
				out[k] = x
			case nil:
			default:
				return nil, rowErrf("%s: want true or false", k)
			}
			continue
		}
		switch x := v.(type) {
		case string:
			out[k] = x
		case json.Number:
			out[k] = x.String()
		case nil:
		default:
			return nil, rowErrf("%s: must be text or a number", k)
		}
	}
	return out, nil
}

type csvReader struct {
	cr       *csv.Reader
	header   []string
	skipLine int
}

func newCSVReader(br *bufio.Reader, skipLine int) (*csvReader, error) {
	cr := csv.NewReader(br)
	cr.FieldsPerRecord = -1
	head, err := cr.Read()
	if err != nil {
		return nil, fmt.Errorf("read csv header: %w", err)
	}
	have := map[string]bool{}
	for i := range head {
		head[i] = strings.ToLower(strings.TrimSpace(head[i]))
		have[head[i]] = true
	}
	var missing []string
	for _, c := range []string{"torrent_id", "title", "published_at", "type"} {
		if !have[c] {
			missing = append(missing, c)
		}
	}
	if !have["size_bytes"] && !have["size"] {
		missing = append(missing, "size_bytes or size")
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("csv header is missing: %s", strings.Join(missing, ", "))
	}
	return &csvReader{cr: cr, header: head, skipLine: skipLine}, nil
}

func (r *csvReader) next() (row, error) {
	for {
		rec, err := r.cr.Read()
		if errors.Is(err, io.EOF) {
			return row{}, io.EOF
		}
		var pe *csv.ParseError
		if errors.As(err, &pe) {
			if pe.StartLine <= r.skipLine {
				continue
			}
			return row{line: pe.StartLine, err: rowErrf("invalid csv: %v", pe.Err)}, nil
		}
		if err != nil {
			return row{}, err
		}
		line, _ := r.cr.FieldPos(0)
		if line <= r.skipLine {
			continue
		}
		if len(rec) > len(r.header) {
			return row{line: line, err: rowErrf("invalid csv: %d fields, header has %d", len(rec), len(r.header))}, nil
		}
		fields := make(map[string]string, len(rec))
		for i, v := range rec {
			fields[r.header[i]] = v
		}
		return row{line: line, fields: fields}, nil
	}
}

func (im *Importer) category(v string) (id *int, name string) {
	v = strings.TrimSpace(v)
	if v == "" {
		return nil, ""
	}
	if n, err := strconv.Atoi(v); err == nil {
		return &n, im.catByID[n].Name
	}
	c, ok := im.catByName[v]
	if !ok {
		c, ok = im.catByLower[strings.ToLower(v)]
	}
	if !ok {
		return nil, v
	}
	cid := c.ID
	return &cid, c.Name
}

func parseCount(f map[string]string, key string) (int, error) {
	v := strings.TrimSpace(f[key])
	if v == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 {
		return 0, rowErrf("%s: must be 0 or more", key)
	}
	return n, nil
}

func parseTime(f map[string]string, key string) (time.Time, error) {
	v := strings.TrimSpace(f[key])
	if v == "" {
		return time.Time{}, rowErrf("%s: required", key)
	}
	t, err := time.Parse(time.RFC3339, v)
	if err != nil {
		return time.Time{}, rowErrf("%s: want RFC 3339 such as 2026-11-29T20:00:00Z, got %q", key, v)
	}
	return t.UTC(), nil
}

// release validates one row and builds the release it describes.
func (im *Importer) release(f map[string]string, now time.Time) (model.Release, error) {
	var r model.Release
	id, err := strconv.ParseInt(strings.TrimSpace(f["torrent_id"]), 10, 64)
	if err != nil || id <= 0 {
		return r, rowErrf("torrent_id: required, a positive whole number")
	}
	if len(f["title"]) > model.MaxTitleBytes {
		return r, rowErrf("title: must be at most %d bytes", model.MaxTitleBytes)
	}
	title := strings.TrimSpace(f["title"])
	if title == "" {
		return r, rowErrf("title: required")
	}
	pub, err := parseTime(f, "published_at")
	if err != nil {
		return r, err
	}
	typ := strings.TrimSpace(f["type"])
	if typ == "" {
		return r, rowErrf("type: required, the site type such as HD1080p")
	}
	var size int64
	switch {
	case strings.TrimSpace(f["size_bytes"]) != "":
		size, err = strconv.ParseInt(strings.TrimSpace(f["size_bytes"]), 10, 64)
		if err != nil || size <= 0 {
			return r, rowErrf("size: size_bytes must be a whole number above 0")
		}
	case strings.TrimSpace(f["size"]) != "":
		size, err = adapter.ParseSize(f["size"])
		if err != nil || size <= 0 {
			return r, rowErrf("size: want text such as 4.14 GiB")
		}
	default:
		return r, rowErrf("size: size_bytes or size is required")
	}
	r = model.Release{TorrentID: id, RawTitle: title, Type: typ, SizeBytes: size, PublishedAt: pub,
		InfoURL: adapter.ReleaseInfoURL(im.baseURL, f["info_url"], id), Source: "import", FirstSeenAt: now, LastSeenAt: now, SeenCount: 1}
	r.CategoryID, r.CategoryName = im.category(f["category"])
	if u := strings.TrimSpace(f["uploader"]); u != "" {
		r.Uploader = &u
	}
	if v := strings.TrimSpace(f["tvdb_id"]); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n <= 0 {
			return model.Release{}, rowErrf("tvdb_id: must be a positive whole number")
		}
		r.TVDBID = &n
		r.TVDBSource = model.TVDBSourceImport
	}
	tmdbKind := strings.ToLower(strings.TrimSpace(f["tmdb_kind"]))
	switch tmdbKind {
	case "", "tv", "movie":
	default:
		return model.Release{}, rowErrf("tmdb_kind: want tv or movie, got %q", strings.TrimSpace(f["tmdb_kind"]))
	}
	if v := strings.TrimSpace(f["tmdb_id"]); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n <= 0 {
			return model.Release{}, rowErrf("tmdb_id: must be a positive whole number")
		}
		if tmdbKind == "tv" {
			r.TMDBID = &n
		}
	}
	if v := strings.ToLower(strings.TrimSpace(f["infohash"])); v != "" {
		if !reInfohash.MatchString(v) {
			return model.Release{}, rowErrf("infohash: want 40 hexadecimal characters")
		}
		r.Infohash = &v
	}
	if v := strings.ToLower(strings.TrimSpace(f["internal"])); v != "" {
		switch v {
		case "true":
			b := true
			r.Internal = &b
		case "false":
			b := false
			r.Internal = &b
		default:
			return model.Release{}, rowErrf("internal: want true or false, got %q", strings.TrimSpace(f["internal"]))
		}
	}
	if f["seeders"] != "" || f["leechers"] != "" || f["completed"] != "" {
		var s model.Snapshot
		for key, dst := range map[string]*int{"seeders": &s.Seeders, "leechers": &s.Leechers, "completed": &s.Completed} {
			if *dst, err = parseCount(f, key); err != nil {
				return model.Release{}, err
			}
		}
		if s.ObservedAt, err = parseTime(f, "observed_at"); err != nil {
			return model.Release{}, rowErrf("observed_at: required with seeders, leechers or completed, as RFC 3339")
		}
		r.Snapshot = &s
	}
	return r, nil
}

type reject struct {
	Line   int    `json:"line"`
	Reason string `json:"reason"`
}

// Import applies one file. It resumes from the checkpoint of an unfinished earlier run of the same
// file (same SHA-256); a finished file is applied again from the start, which changes nothing.
func (im *Importer) Import(ctx context.Context, path string, o Options) (Result, error) {
	var res Result
	format, err := resolveFormat(o.Format, path)
	if err != nil {
		return res, err
	}
	batchSize := o.BatchSize
	if batchSize <= 0 {
		batchSize = DefaultBatchSize
	}
	sha, err := hashFile(path)
	if err != nil {
		return res, fmt.Errorf("import: %w", err)
	}
	run, err := im.st.ImportRun(ctx, sha)
	if err != nil {
		return res, fmt.Errorf("import: read checkpoint: %w", err)
	}
	resume := 0
	if run.FinishedAt.IsZero() && run.LastLine > 0 {
		resume = run.LastLine
	} else {
		run = store.ImportRun{SHA256: sha, StartedAt: im.now().UTC()}
	}
	run.Path = path
	res.SHA256, res.ResumedFrom, res.RejectsPath = sha, resume, path+".rejects.jsonl"
	if resume == 0 {
		if err := os.Remove(res.RejectsPath); err != nil && !errors.Is(err, os.ErrNotExist) {
			return res, fmt.Errorf("import: clear rejects file: %w", err)
		}
	} else if err := trimRejects(res.RejectsPath, resume); err != nil {
		return res, err
	}

	f, err := os.Open(path) // #nosec G304 -- the operator names the import file
	if err != nil {
		return res, fmt.Errorf("import: %w", err)
	}
	defer func() { _ = f.Close() }()
	br := bufio.NewReaderSize(f, 1<<20)
	skipBOM(br)
	var rd reader
	if format == "csv" {
		if rd, err = newCSVReader(br, resume); err != nil {
			return res, fmt.Errorf("import: %w", err)
		}
	} else {
		rd = &jsonlReader{br: br, skipLine: resume}
	}

	var matcher *catalogue.Matcher
	if series, _, err := im.st.Catalogue(ctx); err != nil {
		return res, fmt.Errorf("import: read catalogue: %w", err)
	} else if len(series) > 0 {
		matcher = catalogue.NewMatcher(series)
	}

	var pending []model.Release
	var rejects []reject
	precomputed := map[int64]model.Keys{}
	seenInBatch := map[int64]bool{}
	var rows, batchNo, lastLine int
	lastLine = resume
	flush := func() error {
		if rows == 0 {
			return nil
		}
		// Rejects go first; if the commit below never happens, a resume drops lines past the checkpoint.
		if err := appendRejects(res.RejectsPath, rejects); err != nil {
			return err
		}
		keysForBatch := im.keys
		if len(precomputed) > 0 {
			keysForBatch = func(r model.Release) model.Keys {
				if k, ok := precomputed[r.TorrentID]; ok {
					return k
				}
				return im.keys(r)
			}
		}
		// The rows and the checkpoint commit in one transaction, so a stop cannot split them.
		st, err := im.st.UpsertImportedWithRun(ctx, pending, keysForBatch, func(st store.UpsertStats) store.ImportRun {
			next := run
			next.New += st.New
			next.Duplicate += st.Duplicate + st.Filled
			next.Rejected += len(rejects)
			next.LastLine = lastLine
			return next
		})
		if err != nil {
			return fmt.Errorf("import: %w", err)
		}
		run.New += st.New
		run.Duplicate += st.Duplicate + st.Filled
		run.Rejected += len(rejects)
		run.LastLine = lastLine
		res.Filled += st.Filled
		pending, rejects, rows = nil, nil, 0
		clear(precomputed)
		clear(seenInBatch)
		batchNo++
		if im.afterBatch != nil {
			return im.afterBatch(batchNo)
		}
		return nil
	}

	for {
		if err := ctx.Err(); err != nil {
			return res, fmt.Errorf("import stopped: %w", err)
		}
		rw, err := rd.next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return res, fmt.Errorf("import: read %s: %w", path, err)
		}
		rows++
		lastLine = rw.line
		var rel model.Release
		if rw.err == nil {
			rel, rw.err = im.release(rw.fields, im.now().UTC())
		}
		if rw.err != nil {
			rejects = append(rejects, reject{Line: rw.line, Reason: rw.err.Error()})
		} else {
			firstInBatch := !seenInBatch[rel.TorrentID]
			seenInBatch[rel.TorrentID] = true
			if matcher != nil && rel.TVDBID == nil {
				k := im.keys(rel)
				matcher.Annotate(&rel, k)
				if firstInBatch {
					precomputed[rel.TorrentID] = k
				}
			}
			pending = append(pending, rel)
		}
		if rows >= batchSize {
			if err := flush(); err != nil {
				return fillResult(res, run), err
			}
		}
	}
	if err := flush(); err != nil {
		return fillResult(res, run), err
	}
	run.LastLine = lastLine
	run.FinishedAt = im.now().UTC()
	if err := im.st.SaveImportRun(ctx, run); err != nil {
		return fillResult(res, run), fmt.Errorf("import: save checkpoint: %w", err)
	}
	return fillResult(res, run), nil
}

func fillResult(res Result, run store.ImportRun) Result {
	res.New, res.Duplicate, res.Rejected, res.Lines = run.New, run.Duplicate, run.Rejected, run.LastLine
	return res
}

// trimRejects drops reject lines past the last committed line: a stop after the rejects were
// written but before the checkpoint committed leaves them, and the resume would write them again.
func trimRejects(path string, lastLine int) error {
	b, err := os.ReadFile(path) // #nosec G304 -- next to the import file
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("import: read rejects: %w", err)
	}
	var keep bytes.Buffer
	dropped := false
	for _, ln := range bytes.SplitAfter(b, []byte("\n")) {
		if len(bytes.TrimSpace(ln)) == 0 {
			continue
		}
		var r reject
		if json.Unmarshal(ln, &r) == nil && r.Line > lastLine {
			dropped = true
			continue
		}
		keep.Write(ln)
	}
	if !dropped {
		return nil
	}
	if err := os.WriteFile(path, keep.Bytes(), 0o600); err != nil { // #nosec G306 G304 -- next to the import file
		return fmt.Errorf("import: trim rejects: %w", err)
	}
	return nil
}

func appendRejects(path string, rs []reject) error {
	if len(rs) == 0 {
		return nil
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600) // #nosec G304 -- next to the import file
	if err != nil {
		return fmt.Errorf("import: write rejects: %w", err)
	}
	enc := json.NewEncoder(f)
	for _, r := range rs {
		if err := enc.Encode(r); err != nil {
			_ = f.Close()
			return fmt.Errorf("import: write rejects: %w", err)
		}
	}
	return f.Close()
}

// tsvClean keeps a field on one line.
var tsvClean = strings.NewReplacer("\t", " ", "\r", " ", "\n", " ")

// Export writes releases first seen within since of now as TSV (raw title, category id, type), the
// input format of the normalise subcommand. It returns the number of rows written.
func Export(ctx context.Context, st *store.Store, since time.Duration, now time.Time, w io.Writer) (int, error) {
	if since <= 0 {
		return 0, errors.New("export: the window must be above 0")
	}
	bw := bufio.NewWriter(w)
	n := 0
	err := st.EachFirstSeenSince(ctx, now.Add(-since), func(h store.Hit) error {
		cat := ""
		if h.Release.CategoryID != nil {
			cat = strconv.Itoa(*h.Release.CategoryID)
		}
		if _, err := fmt.Fprintf(bw, "%s\t%s\t%s\n", tsvClean.Replace(h.Release.RawTitle), cat, tsvClean.Replace(h.Release.Type)); err != nil {
			return err
		}
		n++
		return nil
	})
	if err != nil {
		return n, fmt.Errorf("export: %w", err)
	}
	return n, bw.Flush()
}
