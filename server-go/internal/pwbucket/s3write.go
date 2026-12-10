package pwbucket

import (
	"bytes"
	"context"
	"crypto/md5"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// S3's writes: an object whole, one copied in the store, a batch of
// deletes, and a large object in parts.

// copyMax is the largest object S3 copies in one request; a larger one is
// copied in parts of copyPart.
const (
	copyMax  = 5 << 30
	copyPart = 512 << 20
)

func (c *s3Client) put(ctx context.Context, cr Cred, key string, body func() io.Reader, size int64, cond Cond) (string, error) {
	h := http.Header{}
	cond.s3(h)
	res, err := c.send(ctx, cr, call{method: http.MethodPut, u: c.url(key), h: h, body: body, size: size})
	if err != nil {
		return "", err
	}
	res.Body.Close()
	return res.Header.Get("ETag"), nil
}

// s3 sets a condition's headers.
func (c Cond) s3(h http.Header) {
	if c.Absent {
		h.Set("If-None-Match", "*")
	} else if c.Match != "" {
		h.Set("If-Match", c.Match)
	}
}

// source is an object's key as x-amz-copy-source takes it.
func (c *s3Client) source(key string) string {
	return "/" + c.bucket + "/" + escapeKey(key)
}

func (c *s3Client) copy(ctx context.Context, cr Cred, from, to string, size int64) error {
	if size > copyMax {
		return c.copyParts(ctx, cr, from, to, size)
	}
	h := http.Header{}
	h.Set("X-Amz-Copy-Source", c.source(from))
	res, err := c.send(ctx, cr, call{method: http.MethodPut, u: c.url(to), h: h, body: emptyBody, size: 0})
	if err != nil {
		return err
	}
	defer res.Body.Close()
	// A copy can fail after its answer began: the error is then in the body.
	return copyResult(res, cr)
}

var emptyBody = func() io.Reader { return http.NoBody }

// copyResult is the error a 200 answer to a copy may carry.
func copyResult(res *http.Response, cr Cred) error {
	body, _ := io.ReadAll(io.LimitReader(res.Body, 64<<10))
	var x struct {
		XMLName xml.Name
		Code    string `xml:"Code"`
		Message string `xml:"Message"`
	}
	if xml.Unmarshal(body, &x) == nil && x.XMLName.Local == "Error" {
		return &StoreError{Status: http.StatusInternalServerError, Code: x.Code, Message: redact(x.Message, cr.secrets()...)}
	}
	return nil
}

func (c *s3Client) copyParts(ctx context.Context, cr Cred, from, to string, size int64) error {
	id, err := c.startParts(ctx, cr, to)
	if err != nil {
		return err
	}
	var tags []string
	for off, n := int64(0), 1; off < size; off, n = off+copyPart, n+1 {
		u := c.url(to)
		u.RawQuery = "partNumber=" + strconv.Itoa(n) + "&uploadId=" + url.QueryEscape(id)
		h := http.Header{}
		h.Set("X-Amz-Copy-Source", c.source(from))
		h.Set("X-Amz-Copy-Source-Range", fmt.Sprintf("bytes=%d-%d", off, min(off+copyPart, size)-1))
		res, err := c.send(ctx, cr, call{method: http.MethodPut, u: u, h: h, body: emptyBody})
		if err == nil {
			var x struct {
				ETag string `xml:"ETag"`
			}
			body, _ := io.ReadAll(io.LimitReader(res.Body, 64<<10))
			res.Body.Close()
			if xml.Unmarshal(body, &x) != nil || x.ETag == "" {
				err = errors.New("the store's answer to a part of a copy could not be read")
			}
			tags = append(tags, x.ETag)
		}
		if err != nil {
			c.dropParts(context.WithoutCancel(ctx), cr, to, id)
			return err
		}
	}
	return c.finishParts(ctx, cr, to, id, tags)
}

// removeMax is how many keys one DeleteObjects names.
const removeMax = 1000

func (c *s3Client) remove(ctx context.Context, cr Cred, keys []string) error {
	type obj struct {
		Key string `xml:"Key"`
	}
	var x struct {
		XMLName xml.Name `xml:"Delete"`
		Quiet   bool     `xml:"Quiet"`
		Objects []obj    `xml:"Object"`
	}
	x.Quiet = true
	for _, k := range keys {
		x.Objects = append(x.Objects, obj{k})
	}
	body, err := xml.Marshal(x)
	if err != nil {
		return err
	}
	sum := md5.Sum(body)
	sha := sha256.Sum256(body)
	u := c.url("")
	u.RawQuery = "delete="
	h := http.Header{}
	h.Set("Content-MD5", base64.StdEncoding.EncodeToString(sum[:]))
	h.Set("Content-Type", "application/xml")
	res, err := c.send(ctx, cr, call{method: http.MethodPost, u: u, h: h, body: func() io.Reader { return bytes.NewReader(body) }, size: int64(len(body)), sha: hex.EncodeToString(sha[:])})
	if err != nil {
		return err
	}
	defer res.Body.Close()
	var out struct {
		Errors []struct {
			Key     string `xml:"Key"`
			Code    string `xml:"Code"`
			Message string `xml:"Message"`
		} `xml:"Error"`
	}
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 16<<20))
	if err := xml.Unmarshal(raw, &out); err != nil && len(bytes.TrimSpace(raw)) > 0 {
		return errors.New("the store's answer to a delete could not be read")
	}
	for _, e := range out.Errors {
		if e.Code == "NoSuchKey" {
			continue
		}
		st := http.StatusInternalServerError
		if e.Code == "AccessDenied" {
			st = http.StatusForbidden
		}
		return &StoreError{Status: st, Code: e.Code, Message: redact(e.Message, cr.secrets()...)}
	}
	return nil
}

func (c *s3Client) startParts(ctx context.Context, cr Cred, key string) (string, error) {
	u := c.url(key)
	u.RawQuery = "uploads="
	res, err := c.send(ctx, cr, call{method: http.MethodPost, u: u, h: http.Header{}, body: emptyBody})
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

func (c *s3Client) putPart(ctx context.Context, cr Cred, key, id string, n int, body func() io.Reader, size int64) (string, error) {
	u := c.url(key)
	u.RawQuery = "partNumber=" + strconv.Itoa(n) + "&uploadId=" + url.QueryEscape(id)
	res, err := c.send(ctx, cr, call{method: http.MethodPut, u: u, h: http.Header{}, body: body, size: size})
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

func (c *s3Client) finishParts(ctx context.Context, cr Cred, key, id string, tags []string) error {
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
	u := c.url(key)
	u.RawQuery = "uploadId=" + url.QueryEscape(id)
	sha := sha256.Sum256(body)
	h := http.Header{}
	h.Set("Content-Type", "application/xml")
	res, err := c.send(ctx, cr, call{method: http.MethodPost, u: u, h: h, body: func() io.Reader { return bytes.NewReader(body) }, size: int64(len(body)), sha: hex.EncodeToString(sha[:])})
	if err != nil {
		return err
	}
	defer res.Body.Close()
	return copyResult(res, cr)
}

func (c *s3Client) dropParts(ctx context.Context, cr Cred, key, id string) error {
	u := c.url(key)
	u.RawQuery = "uploadId=" + url.QueryEscape(id)
	res, err := c.send(ctx, cr, call{method: http.MethodDelete, u: u, h: http.Header{}})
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

// tagOf is the ETag of an object a GET answered, without its quotes kept
// apart: it is sent back as it came.
func tagOf(h http.Header) string {
	if g := h.Get("X-Goog-Generation"); g != "" {
		return g
	}
	return strings.TrimSpace(h.Get("ETag"))
}
