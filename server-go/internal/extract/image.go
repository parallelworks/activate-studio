package extract

import (
	"github.com/parallelworks/activate-studio/server-go/internal/pwstop"

	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/extract/pytext"
)

const (
	// MinImageBytes skips icons and tiny assets.
	MinImageBytes = 8 * 1024
	// MaxCaptionBytes is the largest image sent to the vision model.
	MaxCaptionBytes = 8 << 20
	captionTimeout  = 180 * time.Second
	// DefaultGateway is the platform's OpenAI-compatible gateway.
	DefaultGateway = "https://activate.parallel.works/api/openai/v1"
	captionPrompt  = "Describe this image in two to four factual sentences for a search index. Then transcribe any visible text labels."
)

// Vision is the image captioner: a vision model through the gateway's
// streaming Responses API, as enrich.py's caption_image calls it.
type Vision struct {
	Model   string // ADE_VISION_MODEL; empty turns captions off
	Key     string // the gateway key
	BaseURL string // PW_GATEWAY_URL; DefaultGateway when empty
	Client  *http.Client
}

func (v Vision) enabled() bool { return v.Model != "" && v.Key != "" }

// VisionFromEnv is the captioner enrich.py would use: ADE_VISION_MODEL,
// PW_GATEWAY_URL, and the key from PW_API_KEY or, failing that, the pw
// CLI's credentials for the gateway's host.
func VisionFromEnv() Vision {
	key := GatewayKey()
	// The index job's own: the key of the person the library is built for.
	if k := os.Getenv(VisionKeyEnv); k != "" {
		key = k
	}
	return Vision{Model: os.Getenv("ADE_VISION_MODEL"), Key: key, BaseURL: os.Getenv("PW_GATEWAY_URL")}
}

// VisionKeyEnv names the key images are described with in place of the
// Studio's: the owner's, for a library built for one person.
const VisionKeyEnv = "STUDIO_VISION_KEY"

// GatewayKey is enrich.py's gateway_key(); "" after Stop using the pw CLI
// (pwstop).
func GatewayKey() string {
	if pwstop.In("") {
		return ""
	}
	if k := os.Getenv("PW_API_KEY"); k != "" {
		return k
	}
	gw := os.Getenv("PW_GATEWAY_URL")
	if gw == "" {
		gw = DefaultGateway
	}
	u, err := url.Parse(gw)
	if err != nil {
		return ""
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	b, err := os.ReadFile(filepath.Join(home, ".config", "pw", "credentials"))
	if err != nil {
		return ""
	}
	ids, err := identities(b)
	if err != nil {
		return ""
	}
	for _, id := range ids {
		if id.Server == u.Host {
			if id.Token != "" {
				return id.Token
			}
			return id.APIKey
		}
	}
	return ""
}

type identity struct {
	Server string `json:"server"`
	Token  string `json:"token"`
	APIKey string `json:"apikey"`
}

// identities are the credentials file's identities in file order, the
// order Python's dict keeps and enrich.py takes the first match in.
func identities(b []byte) ([]identity, error) {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(b, &top); err != nil {
		return nil, err
	}
	raw, ok := top["identities"]
	if !ok {
		return nil, nil
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	if t, err := d.Token(); err != nil || t != json.Delim('{') {
		return nil, errors.New("identities is not an object")
	}
	var out []identity
	for d.More() {
		if _, err := d.Token(); err != nil { // the key
			return nil, err
		}
		var id identity
		if err := d.Decode(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, nil
}

// errCaption is a caption request that failed, which the next pass retries.
var errCaption = errors.New("caption request failed")

// caption describes an image. It returns "" with no error when captions
// are off or the image is too large, and errCaption when the request
// failed, so a picture with nothing to say is told from one that was
// never described.
func (x *Extractor) caption(ctx context.Context, path string, size int64) (string, error) {
	v := x.opt.Vision
	if !v.enabled() || size > MaxCaptionBytes {
		return "", nil
	}
	img, err := os.ReadFile(path)
	if err != nil {
		return "", errCaption
	}
	mime := "image/" + strings.TrimPrefix(Suffix(path), ".")
	if mime == "image/jpg" {
		mime = "image/jpeg"
	}
	body, _ := json.Marshal(map[string]any{
		"model":  v.Model,
		"stream": true,
		"input": []any{map[string]any{"role": "user", "content": []any{
			map[string]any{"type": "input_text", "text": captionPrompt},
			map[string]any{"type": "input_image", "image_url": "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(img)},
		}}},
	})
	base := v.BaseURL
	if base == "" {
		base = DefaultGateway
	}
	ctx, cancel := context.WithTimeout(ctx, captionTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(base, "/")+"/responses", bytes.NewReader(body))
	if err != nil {
		return "", errCaption
	}
	req.Header.Set("Authorization", "Bearer "+v.Key)
	req.Header.Set("Content-Type", "application/json")
	client := v.Client
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		x.log("caption failed %s: %.200s", path, err)
		return "", errCaption
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		x.log("caption failed %s: HTTP %d", path, resp.StatusCode)
		return "", errCaption
	}
	var text strings.Builder
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 64<<10), 16<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		data, ok := strings.CutPrefix(line, "data:")
		if !ok {
			continue
		}
		data = strings.TrimSpace(data)
		if data == "[DONE]" {
			break
		}
		var ev struct {
			Type  string `json:"type"`
			Delta string `json:"delta"`
		}
		if json.Unmarshal([]byte(data), &ev) != nil {
			continue
		}
		if ev.Type == "response.output_text.delta" {
			text.WriteString(ev.Delta)
		}
	}
	if err := sc.Err(); err != nil {
		x.log("caption failed %s: %.200s", path, err)
		return "", errCaption
	}
	return pytext.Strip(text.String()), nil
}

// Image is enrich.py's extract_image_status for the image at file, rel in
// its library: the image's caption and OCR text, and whether the result is complete enough to cache (false when a
// caption request failed, so the next pass asks again). Images under
// MinImageBytes are skipped, except in the chat attachments directory
// (uploads/chat), where the user attached them deliberately. A file that
// is no picture, whatever its name, has no text.
func (x *Extractor) Image(ctx context.Context, file, rel string) (text string, complete bool, err error) {
	st, err := os.Stat(file)
	if err != nil {
		return "", false, err
	}
	dir := path.Dir(rel)
	deliberate := dir == "uploads/chat" || strings.HasSuffix(dir, "/uploads/chat")
	if !deliberate && st.Size() < MinImageBytes {
		return "", true, nil
	}
	at, kind, done, err := pictureOf(file)
	if err != nil {
		return "", false, err
	}
	defer done()
	if kind == "" {
		x.log("not a picture, whatever its name: %s", rel)
		return "", true, nil
	}
	var parts []string
	cap, cerr := x.caption(ctx, at, st.Size())
	if cap != "" {
		parts = append(parts, "Image description:\n"+cap)
	}
	if x.ocr {
		if t, err := x.tesseract(ctx, at, ocrImageTimeout); err == nil {
			if t = pytext.Strip(t); pytext.Len(t) > 20 {
				parts = append(parts, "Text found in image (OCR):\n"+t)
			}
		}
	}
	return strings.Join(parts, "\n\n"), cerr == nil, nil
}

// ImageCacheUsable is enrich.py's image_cache_usable: a cached image
// result is reused unless it is empty while a vision model is configured
// (a successful caption is never empty).
func (x *Extractor) ImageCacheUsable(text string) bool {
	return pytext.Strip(text) != "" || x.opt.Vision.Model == ""
}

// pictureHead is how many of a file's first bytes pictureKind looks at.
const pictureHead = 12

// pictureKind is the kind of picture that begins with b, as its file's
// suffix, and "" for anything else. It takes no more than tesseract's own
// reader does, which takes a file it does not know for a list of the
// pictures to read.
func pictureKind(b []byte) string {
	has := func(at int, s string) bool { return len(b) >= at+len(s) && string(b[at:at+len(s)]) == s }
	switch {
	case has(0, "\x89PNG\r\n\x1a\n"):
		return "png"
	case has(0, "\xff\xd8\xff"):
		return "jpg"
	case has(0, "GIF87a"), has(0, "GIF89a"):
		return "gif"
	case has(0, "RIFF") && has(8, "WEBP"):
		return "webp"
	}
	return ""
}

// pictureOf is a copy of the picture at path, named by its own kind, for
// the programs that read it; kind is "" for a file that is no picture.
// What is looked at is what is copied.
func pictureOf(path string) (at, kind string, done func(), err error) {
	done = func() {}
	in, err := os.Open(path)
	if err != nil {
		return "", "", done, err
	}
	defer in.Close()
	head := make([]byte, pictureHead)
	n, err := io.ReadFull(in, head)
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return "", "", done, err
	}
	if kind = pictureKind(head[:n]); kind == "" {
		return "", "", done, nil
	}
	dir, err := tempFolder("studio-picture-")
	if err != nil {
		return "", "", done, err
	}
	done = func() { os.RemoveAll(dir) }
	at = filepath.Join(dir, strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))+"."+kind)
	out, err := os.OpenFile(at, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err == nil {
		_, err = io.Copy(out, io.MultiReader(bytes.NewReader(head[:n]), in))
		if cerr := out.Close(); err == nil {
			err = cerr
		}
	}
	if err != nil {
		done()
		return "", "", func() {}, err
	}
	return at, kind, done, nil
}

// tempFolder is os.MkdirTemp("", prefix) under the temp folder's real
// path, for files tesseract reads. Its image library, leptonica, takes a
// path that begins with /tmp/ on macOS for one in the account's own temp
// folder (confstr _CS_DARWIN_USER_TEMP_DIR), where the file is not; /tmp
// is a link to /private/tmp there.
func tempFolder(prefix string) (string, error) {
	root := os.TempDir()
	if real, err := filepath.EvalSymlinks(root); err == nil {
		root = real
	}
	return os.MkdirTemp(root, prefix)
}
