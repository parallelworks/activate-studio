package unread

// Kept is what a store that reads its file whole and writes it whole from
// memory knows of the file's last read (Read), so it never writes over one
// it did not read:
//   - Load reads it. One that cannot be read, or is not of the store's
//     kind, answers nil, as none; the store starts from none in memory.
//   - Before is what the store does right before a write. Where the last
//     look found the file not read, it looks again: still not readable, the
//     write is refused (the store keeps its change in memory, or refuses
//     it); not of its kind, it is moved aside (MakeWay) and the write goes
//     on; readable now, its content is answered, for the store to take into
//     memory first, and the write goes on.
//
// The zero Kept is not usable; set IndexBase, File and Kind.
type Kept struct {
	IndexBase, File string
	Kind            func([]byte) bool
	err             error
}

// Load is the file's content: nil where there is none, or it was not read
// (Err says why).
func (k *Kept) Load() []byte {
	b, err := Read(k.IndexBase, k.File, false, k.Kind)
	k.err = err
	if err != nil {
		return nil
	}
	return b
}

// Err is why the last look did not read the file, nil where it did.
func (k *Kept) Err() error { return k.err }

// Refused is whether the last look found the file there and not readable,
// so nothing may be written over it: a NotKind is not refused (Before
// moves it aside).
func (k *Kept) Refused() bool { return Refuses(k.err) }

// Before is called right before a write: nil content and nil error where
// the write goes on as it is; content to take into memory first where the
// file reads again; the refusal where it still cannot be read.
func (k *Kept) Before() ([]byte, error) {
	if k.err == nil {
		return nil, nil
	}
	b, err := Read(k.IndexBase, k.File, false, k.Kind)
	switch {
	case err == nil:
		k.err = nil
		return b, nil
	case Refuses(err):
		k.err = err
		return nil, err
	}
	if err := MakeWay(k.IndexBase, k.File, k.Kind, err); err != nil {
		k.err = err
		return nil, err
	}
	k.err = nil
	return nil, nil
}
