package office

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"io"
	"slices"
)

// Windows metafiles are lists of drawing records. Two kinds of record
// carry whatever the program that wrote them liked, and LibreOffice looks
// in both for files of other kinds, which it opens by what they hold: an
// EMF's comments (EMF+ pictures, other formats of the same drawing) and a
// WMF's escapes (an EMF). So a metafile is written anew from the records
// that draw.

// metafile is a metafile written anew, unpacked; nil for one whose records
// do not add up.
func metafile(b []byte) []byte {
	if bytes.HasPrefix(b, []byte("\x01\x00\x00\x00")) {
		return enhanced(b)
	}
	return windows(b)
}

var order = binary.LittleEndian

// emfDraws says whether an EMF record draws or sets how it is drawn. Not:
// comments (70), escapes (105, 106, 110), what OpenGL draws (102 to 104),
// and colour spaces, which name files of their own.
func emfDraws(kind uint32) bool {
	return kind >= 2 && kind <= 98 && kind != 70 || kind == 108 || kind == 111 || kind >= 114 && kind <= 116 || kind >= 118 && kind <= 120
}

// emfBitmaps is where a record says its bitmaps are, by its kind.
var emfBitmaps = map[uint32][]int{76: {84}, 77: {84}, 78: {84, 108}, 79: {96, 116}, 80: {48}, 81: {48}, 93: {16}, 94: {16}, 95: {12}, 114: {84}, 116: {84}}

func enhanced(b []byte) []byte {
	var out []byte
	count := uint32(0)
	for at := 0; ; {
		if len(b)-at < 8 {
			return nil
		}
		kind, size := order.Uint32(b[at:]), int(order.Uint32(b[at+4:]))
		if size < 8 || size%4 != 0 || size > len(b)-at || (at == 0) != (kind == 1) || at == 0 && (size < 88 || string(b[40:44]) != " EMF") {
			return nil
		}
		rec := b[at : at+size]
		at += size
		keep := kind == 1 || emfDraws(kind)
		for _, where := range emfBitmaps[kind] {
			if len(rec) < where+4 {
				return nil
			}
			if off := order.Uint32(rec[where:]); off != 0 {
				keep = keep && plainBitmap(rec, int64(off))
			}
		}
		if keep && kind == 114 {
			keep = onWhite(rec)
		}
		if keep {
			out = append(out, rec...)
			count++
		}
		if kind == 14 { // the last
			break
		}
	}
	order.PutUint32(out[48:], uint32(len(out)))
	order.PutUint32(out[52:], count)
	return out
}

// onWhite lays the pixels of an alpha blending record on white, as
// LibreOffice draws them without their transparency; false for a record
// whose pixels are not in it.
func onWhite(rec []byte) bool {
	if len(rec) < 100 {
		return false
	}
	head, bits, size := int64(order.Uint32(rec[84:])), int64(order.Uint32(rec[92:])), int64(order.Uint32(rec[96:]))
	if head == 0 || bits+size > int64(len(rec)) || bits < head {
		return head == 0
	}
	// Pixels of 32 bits hold how much each shows, when the record says so.
	if b := rec[head:]; rec[43] != 1 || order.Uint32(b) < 40 || order.Uint16(b[14:]) != 32 {
		return true
	}
	all := uint32(rec[42])
	for p := rec[bits : bits+size/4*4]; len(p) > 0; p = p[4:] {
		rest := 255 - uint32(p[3])*all/255
		for i := range 3 {
			p[i] = byte(min(uint32(p[i])*all/255+rest, 255))
		}
		p[3] = 255
	}
	return true
}

// plainBitmap says whether the bitmap at off is one of pixels, where a
// bitmap may also be a picture file (JPEG, PNG).
func plainBitmap(rec []byte, off int64) bool {
	if off+16 > int64(len(rec)) {
		return false
	}
	head := rec[off:]
	if order.Uint32(head) == 12 { // the oldest, of pixels alone
		return true
	}
	return len(head) >= 40 && order.Uint32(head) >= 40 && order.Uint32(head[16:]) <= 3
}

// wmfDraws are the WMF records that draw or set how it is drawn: all but
// its escapes.
var wmfDraws = []uint16{0x0035, 0x0037, 0x00F7, 0x0102, 0x0103, 0x0104, 0x0105, 0x0106, 0x0107, 0x0108, 0x0127, 0x012A, 0x012B, 0x012C, 0x012D,
	0x012E, 0x0139, 0x0142, 0x0149, 0x01F0, 0x01F9, 0x0201, 0x0209, 0x020A, 0x020B, 0x020C, 0x020D, 0x020E, 0x020F, 0x0211, 0x0213, 0x0214, 0x0220,
	0x0228, 0x0231, 0x0234, 0x02FA, 0x02FB, 0x02FC, 0x0324, 0x0325, 0x0410, 0x0412, 0x0415, 0x0416, 0x0418, 0x0419, 0x041B, 0x041F, 0x0429, 0x0436,
	0x0521, 0x0538, 0x0548, 0x061C, 0x061D, 0x06FF, 0x0817, 0x081A, 0x0830, 0x0922, 0x0940, 0x0A32, 0x0B23, 0x0B41, 0x0D33, 0x0F43}

// wmfBitmaps is where a record's bitmap begins, by its kind.
var wmfBitmaps = map[uint16]int{0x0142: 10, 0x0940: 22, 0x0B41: 26, 0x0D33: 24, 0x0F43: 28}

func windows(b []byte) []byte {
	head := 18
	if bytes.HasPrefix(b, []byte("\xd7\xcd\xc6\x9a")) {
		head += 22 // the place and size it is drawn at
	}
	if len(b) < head {
		return nil
	}
	own := b[head-18:]
	if k := order.Uint16(own); k != 1 && k != 2 || order.Uint16(own[2:]) != 9 {
		return nil
	}
	out := slices.Clone(b[:head])
	most := uint32(0)
	for at := head; ; {
		if len(b)-at < 6 {
			return nil
		}
		words, kind := order.Uint32(b[at:]), order.Uint16(b[at+4:])
		if words < 3 || int64(words)*2 > int64(len(b)-at) {
			return nil
		}
		rec := b[at : at+int(words)*2]
		at += len(rec)
		keep := kind == 0 || slices.Contains(wmfDraws, kind)
		if where := wmfBitmaps[kind]; where > 0 && len(rec) >= where+40 {
			keep = keep && plainBitmap(rec, int64(where))
		}
		if keep {
			out = append(out, rec...)
			most = max(most, words)
		}
		if kind == 0 { // the last
			break
		}
	}
	own = out[head-18:]
	order.PutUint32(own[6:], uint32(len(own)/2))
	order.PutUint32(own[12:], most)
	return out
}

// metafile is the part name written anew, nil for one that is left out.
func (p *pkg) metafile(name string) ([]byte, error) {
	b, err := p.read(name)
	if err != nil {
		return nil, err
	}
	if bytes.HasPrefix(b, []byte("\x1f\x8b")) {
		z, err := gzip.NewReader(bytes.NewReader(b))
		if err != nil {
			return nil, nil
		}
		b, err = io.ReadAll(io.LimitReader(&counted{p, z}, maxXML+1))
		if kept := p.kept(err); kept != nil {
			return nil, kept
		}
		if err != nil || int64(len(b)) > maxXML {
			return nil, nil
		}
	}
	if !isMetafile(b) {
		return nil, nil
	}
	return metafile(b), nil
}
