package unread

// Kept is what a store that reads its file whole and writes it whole from
// memory knows of the file's last read (Read), so it never writes over one
// it did not read:
//   - Load reads it. One that cannot be read, or is not of the store's
//     kind, answers nil, as none; the store starts from none in memory.
//   - Again, at each later look, reads it again while the last read found
//     a fault (cannot be read, or not of its kind): once it reads, its
//     content is answered for the store to take into memory, and where a
//     write was refused meanwhile (Owed) the store writes once there, so
//     what changed meanwhile is in the file.
//   - Before is what the store does right before a write. Where the last
//     read found a fault, it reads again: still not readable, the write is
//     refused (the store keeps its change in memory); not of its kind, it
//     is moved aside (MakeWay) and the write goes on; readable now, its
//     content is answered, for the store to take into memory first, and
//     the write goes on.
//
// A file that goes bad after a read that found none is not looked at
// again: memory holds all that was in it, and the next write puts a good
// file back, so nothing is lost.
//
// The zero Kept is not usable; set IndexBase, File and Kind.
type Kept struct {
	IndexBase, File string
	Kind            func([]byte) bool
	err             error
	owed            bool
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

// Err is why the last read did not read the file, nil where it did.
func (k *Kept) Err() error { return k.err }

// Again reads the file again where the last read found a fault: ok once it
// reads, with its content. A file still not of its kind is left where it
// is (only a write moves it).
func (k *Kept) Again() ([]byte, bool) {
	if k.err == nil {
		return nil, false
	}
	b := k.Load()
	return b, k.err == nil
}

// Owed is whether a write was refused since the file was last written:
// the store writes once the file reads again (Again).
func (k *Kept) Owed() bool { return k.owed }

// Before is called right before a write: nil content and nil error where
// the write goes on as it is; content to take into memory first where the
// file reads again; the refusal where it still cannot be read.
func (k *Kept) Before() ([]byte, error) {
	if k.err == nil {
		k.owed = false
		return nil, nil
	}
	b, err := Read(k.IndexBase, k.File, false, k.Kind)
	switch {
	case err == nil:
		k.err, k.owed = nil, false
		return b, nil
	case Refuses(err):
		k.err, k.owed = err, true
		return nil, err
	}
	if err := MakeWay(k.IndexBase, k.File, k.Kind, err); err != nil {
		k.err, k.owed = err, true
		return nil, err
	}
	k.err, k.owed = nil, false
	return nil, nil
}
