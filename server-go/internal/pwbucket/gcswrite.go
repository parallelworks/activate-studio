package pwbucket

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
)

// Google Cloud Storage's writes, with the bucket's access token: through
// the JSON interface an object whole, a copy (rewrite) and a delete, and
// through the XML interface, which takes the same token, a large object in
// parts as S3 takes it.

func (c *gcsClient) root() string {
	if c.base == "" {
		return "https://" + gcsHost
	}
	return strings.TrimSuffix(c.base, "/")
}

// object is an object's name as a JSON path takes it.
func gcsName(key string) string { return strings.ReplaceAll(escapeKey(key), "/", "%2F") }

// send makes one request with the token and gives Google's error as a
// StoreError.
func (c *gcsClient) send(ctx context.Context, cr Cred, method, u string, h http.Header, body func() io.Reader, size int64) (*http.Response, error) {
	if cr.Bearer == "" {
		return nil, errors.New("pw buckets get-token gave no Google access token for this bucket")
	}
	var b io.Reader
	if body != nil {
		b = body()
	}
	req, err := http.NewRequestWithContext(ctx, method, u, b)
	if err != nil {
		return nil, err
	}
	for k, v := range h {
		req.Header[k] = v
	}
	if body != nil {
		req.ContentLength = size
		if size == 0 {
			req.Body = http.NoBody
		}
	}
	req.Header.Set("Authorization", "Bearer "+cr.Bearer)
	res, err := c.hc.Do(req)
	if err != nil {
		return nil, plainURL(err)
	}
	if res.StatusCode/100 == 2 {
		return res, nil
	}
	defer res.Body.Close()
	e := &StoreError{Status: res.StatusCode}
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 64<<10))
	var j struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	var x struct {
		Code    string `xml:"Code"`
		Message string `xml:"Message"`
	}
	if json.Unmarshal(raw, &j) == nil && j.Error.Message != "" {
		e.Message = redact(j.Error.Message, cr.secrets()...)
	} else if xml.Unmarshal(raw, &x) == nil {
		e.Code, e.Message = x.Code, redact(x.Message, cr.secrets()...)
	}
	return nil, e
}

func (c *gcsClient) put(ctx context.Context, cr Cred, key string, body func() io.Reader, size int64, cond Cond) (string, error) {
	q := url.Values{"uploadType": {"media"}, "name": {key}, "fields": {"generation"}}
	if cond.Absent {
		q.Set("ifGenerationMatch", "0")
	} else if cond.Match != "" {
		q.Set("ifGenerationMatch", cond.Match)
	}
	u := c.root() + "/upload/storage/v1/b/" + url.PathEscape(c.bucket) + "/o?" + q.Encode()
	h := http.Header{}
	h.Set("Content-Type", "application/octet-stream")
	res, err := c.send(ctx, cr, http.MethodPost, u, h, body, size)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	var x struct {
		Generation string `json:"generation"`
	}
	json.NewDecoder(io.LimitReader(res.Body, 64<<10)).Decode(&x)
	return x.Generation, nil
}

func (c *gcsClient) copy(ctx context.Context, cr Cred, from, to string, _ int64) error {
	b := url.PathEscape(c.bucket)
	token := ""
	for range 1000 {
		q := url.Values{"fields": {"done,rewriteToken"}}
		if token != "" {
			q.Set("rewriteToken", token)
		}
		u := c.root() + "/storage/v1/b/" + b + "/o/" + gcsName(from) + "/rewriteTo/b/" + b + "/o/" + gcsName(to) + "?" + q.Encode()
		res, err := c.send(ctx, cr, http.MethodPost, u, http.Header{}, emptyBody, 0)
		if err != nil {
			return err
		}
		var x struct {
			Done  bool   `json:"done"`
			Token string `json:"rewriteToken"`
		}
		err = json.NewDecoder(io.LimitReader(res.Body, 64<<10)).Decode(&x)
		res.Body.Close()
		if err != nil {
			return errors.New("the store's answer to a copy could not be read")
		}
		if x.Done {
			return nil
		}
		token = x.Token
	}
	return errors.New("the store's copy did not end")
}

// removeJobs is how many deletes are asked of Google at once.
const removeJobs = 8

func (c *gcsClient) remove(ctx context.Context, cr Cred, keys []string) error {
	var (
		wg    sync.WaitGroup
		mu    sync.Mutex
		first error
		next  = make(chan string)
	)
	for range min(removeJobs, len(keys)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for k := range next {
				res, err := c.send(ctx, cr, http.MethodDelete, c.root()+"/storage/v1/b/"+url.PathEscape(c.bucket)+"/o/"+gcsName(k), http.Header{}, nil, 0)
				var se *StoreError
				if err == nil {
					res.Body.Close()
				} else if errors.As(err, &se) && se.Status == http.StatusNotFound {
					err = nil
				}
				if err != nil {
					mu.Lock()
					if first == nil {
						first = err
					}
					mu.Unlock()
				}
			}
		}()
	}
	for _, k := range keys {
		mu.Lock()
		stop := first != nil
		mu.Unlock()
		if stop || ctx.Err() != nil {
			break
		}
		next <- k
	}
	close(next)
	wg.Wait()
	if first == nil {
		first = ctx.Err()
	}
	return first
}

// xmlURL is an object's address in the XML interface.
func (c *gcsClient) xmlURL(key, query string) string {
	return c.root() + "/" + url.PathEscape(c.bucket) + "/" + escapeKey(key) + "?" + query
}

func (c *gcsClient) startParts(ctx context.Context, cr Cred, key string) (string, error) {
	res, err := c.send(ctx, cr, http.MethodPost, c.xmlURL(key, "uploads"), http.Header{}, emptyBody, 0)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	var x struct {
		UploadID string `xml:"UploadId"`
	}
	if err := xml.NewDecoder(io.LimitReader(res.Body, 64<<10)).Decode(&x); err != nil || x.UploadID == "" {
		return "", errors.New("the store's answer to starting an upload could not be read")
	}
	return x.UploadID, nil
}

func (c *gcsClient) putPart(ctx context.Context, cr Cred, key, id string, n int, body func() io.Reader, size int64) (string, error) {
	res, err := c.send(ctx, cr, http.MethodPut, c.xmlURL(key, "partNumber="+strconv.Itoa(n)+"&uploadId="+url.QueryEscape(id)), http.Header{}, body, size)
	if err != nil {
		return "", err
	}
	res.Body.Close()
	tag := res.Header.Get("ETag")
	if tag == "" {
		return "", errors.New("the store gave no ETag for a part")
	}
	return tag, nil
}

func (c *gcsClient) finishParts(ctx context.Context, cr Cred, key, id string, tags []string) error {
	type part struct {
		N    int    `xml:"PartNumber"`
		ETag string `xml:"ETag"`
	}
	var x struct {
		XMLName xml.Name `xml:"CompleteMultipartUpload"`
		Parts   []part   `xml:"Part"`
	}
	for i, t := range tags {
		x.Parts = append(x.Parts, part{i + 1, t})
	}
	body, err := xml.Marshal(x)
	if err != nil {
		return err
	}
	h := http.Header{}
	h.Set("Content-Type", "application/xml")
	res, err := c.send(ctx, cr, http.MethodPost, c.xmlURL(key, "uploadId="+url.QueryEscape(id)), h, func() io.Reader { return bytes.NewReader(body) }, int64(len(body)))
	if err != nil {
		return err
	}
	defer res.Body.Close()
	return copyResult(res, cr)
}

func (c *gcsClient) dropParts(ctx context.Context, cr Cred, key, id string) error {
	res, err := c.send(ctx, cr, http.MethodDelete, c.xmlURL(key, "uploadId="+url.QueryEscape(id)), http.Header{}, nil, 0)
	if err != nil {
		var se *StoreError
		if errors.As(err, &se) && se.Status == http.StatusNotFound {
			return nil
		}
		return err
	}
	res.Body.Close()
	return nil
}
