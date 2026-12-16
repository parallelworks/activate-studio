package extdb

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

// GGUF pooling types, as llama.cpp numbers them (<arch>.pooling_type).
const (
	PoolingNone = 0
	PoolingMean = 1
	PoolingCLS  = 2
)

// PoolingTypes names the pooling types a caller may ask for.
var PoolingTypes = map[string]uint32{"mean": PoolingMean, "cls": PoolingCLS}

// ggufHeader is what a GGUF file's header says about pooling, and where
// its parts are.
type ggufHeader struct {
	version             uint32
	tensors, kvs        uint64
	arch                string
	pooling             uint32
	hasPooling          bool
	alignment           uint64
	kvStart, kvEnd      int64 // the metadata key/value pairs
	infoEnd, dataOffset int64 // the end of the tensor infos; the tensor data
}

var errNotGGUF = errors.New("not a GGUF file")

// ggufValueSizes are the sizes of GGUF's fixed-size value types.
var ggufValueSizes = map[uint32]int64{0: 1, 1: 1, 2: 2, 3: 2, 4: 4, 5: 4, 6: 4, 7: 1, 10: 8, 11: 8, 12: 8}

type ggufReader struct {
	r   *bufio.Reader
	pos int64
	err error
}

func (g *ggufReader) read(n int64) []byte {
	if g.err != nil {
		return nil
	}
	if n < 0 || n > 1<<30 {
		g.err = errNotGGUF
		return nil
	}
	b := make([]byte, n)
	_, g.err = io.ReadFull(g.r, b)
	g.pos += n
	return b
}

func (g *ggufReader) u32() uint32 {
	if b := g.read(4); b != nil {
		return binary.LittleEndian.Uint32(b)
	}
	return 0
}

func (g *ggufReader) u64() uint64 {
	if b := g.read(8); b != nil {
		return binary.LittleEndian.Uint64(b)
	}
	return 0
}

func (g *ggufReader) str() string { return string(g.read(int64(g.u64()))) }

// value reads a value of type t, returning its bytes when it is a string
// or of a fixed size.
func (g *ggufReader) value(t uint32) []byte {
	if n, ok := ggufValueSizes[t]; ok {
		return g.read(n)
	}
	switch t {
	case 8:
		return g.read(int64(g.u64()))
	case 9:
		at, n := g.u32(), g.u64()
		for i := uint64(0); i < n && g.err == nil; i++ {
			g.value(at)
		}
	default:
		if g.err == nil {
			g.err = fmt.Errorf("GGUF value type %d", t)
		}
	}
	return nil
}

// readGGUFHeader reads a GGUF file's header up to its tensor data.
func readGGUFHeader(path string) (ggufHeader, error) {
	var h ggufHeader
	f, err := os.Open(path)
	if err != nil {
		return h, err
	}
	defer f.Close()
	g := &ggufReader{r: bufio.NewReaderSize(f, 1<<16)}
	if string(g.read(4)) != "GGUF" {
		return h, fmt.Errorf("%s: %w", path, errNotGGUF)
	}
	h.version, h.tensors, h.kvs, h.alignment = g.u32(), g.u64(), g.u64(), 32
	h.kvStart = g.pos
	poolingAt := map[string][]byte{}
	for i := uint64(0); i < h.kvs && g.err == nil; i++ {
		k, t := g.str(), g.u32()
		v := g.value(t)
		switch {
		case k == "general.architecture" && t == 8:
			h.arch = string(v)
		case k == "general.alignment" && t == 4 && v != nil:
			h.alignment = uint64(binary.LittleEndian.Uint32(v))
		case t == 4 && v != nil && strings.HasSuffix(k, ".pooling_type"):
			poolingAt[strings.TrimSuffix(k, ".pooling_type")] = v
		}
	}
	h.kvEnd = g.pos
	for i := uint64(0); i < h.tensors && g.err == nil; i++ {
		g.str()
		nd := g.u32()
		g.read(8 * int64(nd))
		g.u32()
		g.u64()
	}
	h.infoEnd = g.pos
	if g.err != nil {
		return h, fmt.Errorf("%s: %w", path, g.err)
	}
	if h.alignment == 0 {
		h.alignment = 32
	}
	h.dataOffset = int64((uint64(h.infoEnd) + h.alignment - 1) / h.alignment * h.alignment)
	if h.arch == "" {
		return h, fmt.Errorf("%s: no general.architecture", path)
	}
	if v, ok := poolingAt[h.arch]; ok {
		h.pooling, h.hasPooling = binary.LittleEndian.Uint32(v), true
	}
	return h, nil
}

// GGUFPooling is the pooling a GGUF model declares (<arch>.pooling_type),
// and whether it declares one.
func GGUFPooling(path string) (pooling uint32, declared bool, err error) {
	h, err := readGGUFHeader(path)
	return h.pooling, h.hasPooling, err
}

// WriteGGUFWithPooling copies a GGUF model that declares no pooling to dst,
// adding <arch>.pooling_type. The tensor data is copied unchanged, at the
// alignment the file asks for.
func WriteGGUFWithPooling(src, dst string, pooling uint32) error {
	h, err := readGGUFHeader(src)
	if err != nil {
		return err
	}
	if h.hasPooling {
		return fmt.Errorf("%s already declares %s.pooling_type %d", src, h.arch, h.pooling)
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	section := func(from, to int64) ([]byte, error) {
		b := make([]byte, to-from)
		_, err := in.ReadAt(b, from)
		return b, err
	}
	kvs, err := section(h.kvStart, h.kvEnd)
	if err != nil {
		return err
	}
	infos, err := section(h.kvEnd, h.infoEnd)
	if err != nil {
		return err
	}
	key := h.arch + ".pooling_type"
	var head []byte
	head = append(head, "GGUF"...)
	head = binary.LittleEndian.AppendUint32(head, h.version)
	head = binary.LittleEndian.AppendUint64(head, h.tensors)
	head = binary.LittleEndian.AppendUint64(head, h.kvs+1)
	head = append(head, kvs...)
	head = binary.LittleEndian.AppendUint64(head, uint64(len(key)))
	head = append(head, key...)
	head = binary.LittleEndian.AppendUint32(head, 4) // uint32
	head = binary.LittleEndian.AppendUint32(head, pooling)
	head = append(head, infos...)
	if pad := (h.alignment - uint64(len(head))%h.alignment) % h.alignment; pad > 0 {
		head = append(head, make([]byte, pad)...)
	}
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := out.Write(head); err != nil {
		out.Close()
		return err
	}
	if _, err := in.Seek(h.dataOffset, io.SeekStart); err != nil {
		out.Close()
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}
