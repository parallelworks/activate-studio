package embed

import (
	"context"
	"crypto/sha1"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"sync"
)

// An endpoint model's vectors, beside the offline model's gvec. A library
// that selects a model served by an OpenAI-compatible endpoint
// (index.Settings.EmbedModel) has its passages embedded with that model as
// well as the offline one; its vectors go into the folder's studio_vectors
// table, keyed by the model's name and native dimensions. The walk reads
// them per configured model (gufi.OnePassStages), so a folder keeps its
// text and its offline vectors and only gains the new model's rank.

// studioVectorsTable is a folder's table: one row per passage of the
// library's selected model, a passage being one window of a gchunk. A pass
// replaces the table's rows whole: gchunks cids are assigned 1..n in file
// order on every write of a folder, so a row left from another model (or
// from before a rewrite) could name text it was not computed from. The walk
// matches a model by name and dimensions, so it never compares two models'
// distances.
const studioVectorsTable = `CREATE TABLE studio_vectors (
	cid INTEGER NOT NULL,
	model TEXT NOT NULL,
	part INTEGER NOT NULL,
	dims INTEGER NOT NULL,
	v BLOB NOT NULL,
	PRIMARY KEY (cid, model, part))`

// EndpointHash is the hash of a passage embedded whole with an endpoint
// model: the endpoint, the model and every character of the text. The
// pass puts the passage's cut (CutVersion) in front of it for the cache
// key, so a window change re-embeds even a passage whose text is the same.
// The endpoint is part of it because the same model name at another
// endpoint answers different vectors; ChunkHash keeps the first
// offlineWindow.Cap characters, which is what the offline model reads,
// while an endpoint model is asked for the whole chunk, so its key must
// tell two passages that differ only past that cut apart.
func EndpointHash(endpoint, model, text string) string {
	h := sha1.Sum([]byte("endpoint\x00" + endpoint + "\x00" + model + "\x00" + text))
	return hex.EncodeToString(h[:])
}

// endpointPass embeds every folder's passages with the library's endpoint
// model and writes them into its studio_vectors table. It runs after the
// offline pass has written gchunks and gvec, and never in their place.
// Errors are per folder: one that cannot be embedded is reported, and its
// table is dropped so nothing stale is read against its passages, as the
// offline pass drops a folder's vectors when it cannot write them. used
// collects the cache keys the pass read or wrote, so a prune keeps them as
// it keeps the offline model's.
func endpointPass(ctx context.Context, o PassOptions, dbs []string, cachePath string, used map[string]bool, ws *endpointWindow) (int, []string, error) {
	cache, err := OpenCache(cachePath)
	if err != nil {
		return 0, nil, err
	}
	defer cache.Close()
	client := &OpenAI{
		BaseURL: o.Endpoint, APIKey: o.EndpointKey, Model: o.EmbedModel,
		Batch: o.EndpointBatch,
	}
	if ws == nil {
		ws = newEndpointWindow(ctx, o)
	}
	sem := make(chan struct{}, max(1, min(o.Jobs, 4)))
	var mu sync.Mutex
	var wg sync.WaitGroup
	total := 0
	var errs []string
	for _, f := range dbs {
		if ctx.Err() != nil {
			break
		}
		wg.Add(1)
		sem <- struct{}{}
		go func(f string) {
			defer wg.Done()
			defer func() { <-sem }()
			n, hs, err := endpointFolder(ctx, o, client, cache, f, ws)
			mu.Lock()
			defer mu.Unlock()
			for _, h := range hs {
				used[h] = true
			}
			if err != nil {
				errs = append(errs, fmt.Sprintf("%s: %v", f, err))
				return
			}
			total += n
		}(f)
	}
	wg.Wait()
	return total, errs, nil
}

// endpointWindow is the window a pass cuts its endpoint model's passages
// at. It starts at the limit the endpoint reports, the one set in Settings,
// the one a pass learned or the default; a passage the endpoint refuses as
// too long narrows it, and the size that works is kept for the rest of the
// run, written to WindowFile for the next, and named in the log.
type endpointWindow struct {
	mu       sync.Mutex
	win      Window
	why      string
	start    int
	file     string
	endpoint string
	model    string
	// noChangeAt is the cap at which a refusal that names the window itself
	// was answered by asking again at it, so the next one there cuts
	// smaller instead of looping.
	noChangeAt int
}

func newEndpointWindow(ctx context.Context, o PassOptions) *endpointWindow {
	learned := ReadWindow(o.WindowFile, o.Endpoint, o.EmbedModel)
	client := &OpenAI{BaseURL: o.Endpoint, APIKey: o.EndpointKey, Model: o.EmbedModel}
	win, why := ResolveEndpointWindow(ctx, client, o.EndpointChars, learned)
	w := &endpointWindow{win: win, why: why, start: win.Cap, file: o.WindowFile, endpoint: o.Endpoint, model: o.EmbedModel}
	if w.file != "" && win.Cap != learned {
		WriteWindow(w.file, w.endpoint, w.model, win.Cap)
	}
	return w
}

func (w *endpointWindow) window() Window {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.win
}

func (w *endpointWindow) cap() int { return w.window().Cap }

// narrowed is the window the pass started at and the one it ended at.
func (w *endpointWindow) narrowed() (int, int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.start, w.win.Cap
}

// shrink narrows the window after the endpoint refused a passage, and
// keeps the new size. from and to are the caps before and after; ok is
// false when the window cannot shrink further.
func (w *endpointWindow) shrink(err error) (from, to int, ok bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	next, ok := NarrowWindow(w.win, err)
	if !ok {
		return 0, 0, false
	}
	if next.Cap == w.win.Cap {
		// The refusal names this very window: another folder has already
		// narrowed to it, or the server counts a passage a little longer
		// than its characters. Ask again here once, then cut smaller, so a
		// passage the server still refuses is never left without a vector.
		if w.noChangeAt == w.win.Cap {
			next = WindowForChars(max(MinEndpointChars, w.win.Cap*3/4))
			w.noChangeAt = 0
		} else {
			w.noChangeAt = w.win.Cap
		}
	} else {
		w.noChangeAt = 0
	}
	from, w.win = w.win.Cap, next
	if w.file != "" {
		WriteWindow(w.file, w.endpoint, w.model, next.Cap)
	}
	return from, next.Cap, true
}

// maxEndpointRetries bounds how often one folder is cut again after a
// refusal: each narrows the window to three quarters of the last, so from
// the default 800 characters eight reach 78, and the whole-library pass
// that follows reaches MinEndpointChars if a folder is still refused.
const maxEndpointRetries = 8

// endpointPart is one window of a folder's gchunk and its cache key.
type endpointPart struct {
	cid  int64
	part int
	text string
	h    string
}

// endpointFolder writes one folder's vectors for o.EmbedModel. A folder
// with no gchunks has no passages to embed (an older index, or one whose
// meaning depth never reached here), and its table, if any, is stale. It
// returns the cache keys of the passages it covered. A failure drops the
// folder's table first: its rows were written for other text (or another
// model), and the pass reports the failure so the next sync tries again.
func endpointFolder(ctx context.Context, o PassOptions, client *OpenAI, cache *sql.DB, file string, ws *endpointWindow) (int, []string, error) {
	db, err := openDB(file, false)
	if err != nil {
		return 0, nil, err
	}
	defer db.Close()
	var one int
	err = db.QueryRow("SELECT 1 FROM sqlite_master WHERE name = 'gchunks'").Scan(&one)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		// No passages: an older index, or one whose meaning depth never
		// reached here. Its table, if any, names passages that are gone.
		return 0, nil, dropStudioVectors(db)
	case err != nil:
		// The probe failed; the drop may fail too, and then the error
		// that matters is the probe's.
		dropStudioVectors(db)
		return 0, nil, err
	}
	for attempt := 0; ; attempt++ {
		// The endpoint model's window: a gchunk longer than it is embedded
		// as several passages, so every character gets a vector. A refusal
		// narrows the window and the folder is cut and asked again.
		win := ws.window()
		rows, err := db.Query("SELECT cid, ctext FROM gchunks ORDER BY cid")
		if err != nil {
			dropStudioVectors(db)
			return 0, nil, err
		}
		var parts []endpointPart
		for rows.Next() {
			var cid int64
			var text sql.NullString
			if err := rows.Scan(&cid, &text); err != nil {
				rows.Close()
				dropStudioVectors(db)
				return 0, nil, err
			}
			if text.String == "" {
				continue
			}
			for part, p := range Passages(text.String, win) {
				// The cut is part of the key: a window change re-embeds,
				// even a passage whose text happens to be the same.
				parts = append(parts, endpointPart{cid: cid, part: part, text: p, h: CutVersion(win) + ":" + EndpointHash(o.Endpoint, o.EmbedModel, p)})
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			dropStudioVectors(db)
			return 0, nil, err
		}
		if len(parts) == 0 {
			return 0, nil, dropStudioVectors(db)
		}
		hs := make([]string, len(parts))
		for i, p := range parts {
			hs[i] = p.h
		}
		// fail drops the folder's rows before reporting: none of them may be
		// read against the passages this pass could not embed.
		fail := func(err error) (int, []string, error) {
			dropStudioVectors(db)
			return 0, hs, err
		}
		blobs := make([][]byte, len(parts))
		var missing []int
		st, err := cache.Prepare("SELECT v FROM emb WHERE h = ?")
		if err != nil {
			return fail(err)
		}
		for i, p := range parts {
			var v []byte
			if err := st.QueryRow(p.h).Scan(&v); err == nil && len(v) > 0 {
				blobs[i] = v
				continue
			}
			missing = append(missing, i)
		}
		st.Close()
		retry := false
		if len(missing) > 0 {
			batch := o.EndpointBatch
			if batch <= 0 {
				batch = 32
			}
			dims := 0
			for lo := 0; lo < len(missing); lo += batch {
				if err := ctx.Err(); err != nil {
					return fail(err)
				}
				hi := min(lo+batch, len(missing))
				texts := make([]string, hi-lo)
				for j := lo; j < hi; j++ {
					texts[j-lo] = parts[missing[j]].text
				}
				res, err := client.EmbedTexts(ctx, texts)
				if err != nil {
					// Too long for the model: cut smaller and ask again.
					// Every other failure drops the folder's rows.
					if from, to, ok := ws.shrink(err); ok {
						if to < from {
							fmt.Fprintf(o.Err, "endpoint: %s refused a passage cut at %d characters; passages are cut to %d now\n", o.EmbedModel, from, to)
						} else {
							fmt.Fprintf(o.Err, "endpoint: %s refused a passage cut at %d characters; asking again at %d\n", o.EmbedModel, from, to)
						}
						retry = true
						break
					}
					return fail(err)
				}
				if res.Dims == 0 {
					return fail(fmt.Errorf("embed: %s answered no dimensions", o.EmbedModel))
				}
				if dims == 0 {
					dims = res.Dims
				} else if res.Dims != dims {
					return fail(fmt.Errorf("embed: %s answered %d dimensions, then %d", o.EmbedModel, dims, res.Dims))
				}
				insert := make([][2]any, hi-lo)
				for j := lo; j < hi; j++ {
					v := res.Vectors[j-lo]
					if len(v) != dims*4 {
						return fail(fmt.Errorf("embed: %s answered %d bytes for %d dimensions", o.EmbedModel, len(v), dims))
					}
					blobs[missing[j]] = v
					insert[j-lo] = [2]any{parts[missing[j]].h, v}
				}
				if err := insertRows(cache, insert); err != nil {
					return fail(err)
				}
			}
		}
		if retry {
			if attempt >= maxEndpointRetries {
				return fail(fmt.Errorf("embed: %s still refuses passages at %d characters", o.EmbedModel, ws.cap()))
			}
			continue
		}
		n, err := writeStudioVectors(db, o.EmbedModel, parts, blobs)
		if err != nil {
			return fail(err)
		}
		return n, hs, nil
	}
}

// writeStudioVectors replaces a folder's rows in one transaction, so a
// reader sees the previous vectors or the new ones, never a folder without
// its model. All rows go, not just the model's: a row another model wrote
// would name a cid the folder's gchunks now assign to other text.
func writeStudioVectors(db *sql.DB, model string, parts []endpointPart, blobs [][]byte) (int, error) {
	dims := 0
	for _, v := range blobs {
		if dims == 0 {
			dims = len(v) / 4
		}
		if len(v) != dims*4 {
			return 0, fmt.Errorf("embed: %s vectors of %d and %d bytes in one folder", model, dims*4, len(v))
		}
	}
	tx, err := db.Begin()
	if err != nil {
		return 0, err
	}
	// The table is replaced whole, so a table written before passages had
	// a part is made again.
	if _, err := tx.Exec("DROP TABLE IF EXISTS studio_vectors"); err != nil {
		tx.Rollback()
		return 0, err
	}
	if _, err := tx.Exec(studioVectorsTable); err != nil {
		tx.Rollback()
		return 0, err
	}
	st, err := tx.Prepare("INSERT INTO studio_vectors (cid, model, part, dims, v) VALUES (?, ?, ?, ?, ?)")
	if err != nil {
		tx.Rollback()
		return 0, err
	}
	for i, p := range parts {
		if _, err := st.Exec(p.cid, model, p.part, dims, blobs[i]); err != nil {
			st.Close()
			tx.Rollback()
			return 0, err
		}
	}
	st.Close()
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return len(parts), nil
}

// dropStudioVectors removes a folder's endpoint vectors, for a folder whose
// passages are gone: the vectors named a passage that no longer exists.
func dropStudioVectors(db *sql.DB) error {
	_, err := db.Exec("DROP TABLE IF EXISTS studio_vectors")
	return err
}

// clearStudioVectors drops each folder's endpoint vectors, for a library
// whose setting no longer selects an endpoint model: the rows name a model
// the walk is not configured for and only grow stale. A folder without the
// table is not written to, so a library that never used an endpoint model
// leaves its indexes as they were.
func clearStudioVectors(ctx context.Context, dbs []string) (int, []string) {
	sem := make(chan struct{}, 4)
	var mu sync.Mutex
	var wg sync.WaitGroup
	cleared := 0
	var errs []string
	for _, f := range dbs {
		if ctx.Err() != nil {
			break
		}
		wg.Add(1)
		sem <- struct{}{}
		go func(f string) {
			defer wg.Done()
			defer func() { <-sem }()
			db, err := openDB(f, false)
			if err != nil {
				mu.Lock()
				errs = append(errs, fmt.Sprintf("%s: %v", f, err))
				mu.Unlock()
				return
			}
			defer db.Close()
			var one int
			err = db.QueryRow("SELECT 1 FROM sqlite_master WHERE name = 'studio_vectors'").Scan(&one)
			if errors.Is(err, sql.ErrNoRows) {
				return
			}
			if err == nil {
				err = dropStudioVectors(db)
			}
			if err != nil {
				mu.Lock()
				errs = append(errs, fmt.Sprintf("%s: %v", f, err))
				mu.Unlock()
				return
			}
			mu.Lock()
			cleared++
			mu.Unlock()
		}(f)
	}
	wg.Wait()
	return cleared, errs
}
