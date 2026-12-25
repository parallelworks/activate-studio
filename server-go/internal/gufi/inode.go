package gufi

import "fmt"

// InodeText is SQL for an inode as GUFI keeps it, the unsigned number as
// decimal text, whatever the column holds: GUFI main writes entries,
// summary and xattrs inodes as text, and the inode of GUFI's common
// external database schema as text too (ext_assets, ext_bm25,
// ext_vectors), while an index from an earlier GUFI or an external
// database written before that change holds integers. An integer is
// printed unsigned (printf's %u), so a large inode stored as its signed
// 64-bit pattern reads as GUFI writes it.
//
// A join compares InodeText of both sides. A bare comparison does not
// work across these: SQLite gives a column's affinity to the other side,
// so an INTEGER column turns the text of an inode above 2^63-1 into a
// floating-point number, which matches no integer and collides with its
// neighbours, and CAST(inode AS INT64) makes every such inode
// 9223372036854775807.
//
// It is written to cost one comparison and a cast for the common row: a
// non-negative integer prints the same either way, and text, a blob or
// NULL is never below 0, so only a negative value is asked its type, and
// only a negative integer, a large inode stored as its signed pattern, is
// printed unsigned. It gives what the plain form, CASE WHEN typeof(col) =
// 'integer' THEN printf('%u', col) ELSE CAST(col AS TEXT) END, gives for
// every value (TestInodeTextIsThePlainForm), and the search reads it for
// every vector of a folder, where the plain form took a sixth longer.
func InodeText(col string) string {
	return fmt.Sprintf("(CASE WHEN %s < 0 THEN iif(typeof(%s) = 'integer', printf('%%u', %s), CAST(%s AS TEXT)) ELSE CAST(%s AS TEXT) END)", col, col, col, col, col)
}

// InodeJoin is the condition that matches a record of GUFI's common
// external database schema to its entry: inode as unsigned text, mtime
// as an integer. rec and ent are column references (x.inode, e.inode).
func InodeJoin(recInode, recMtime, entInode, entMtime string) string {
	return InodeText(recInode) + " = " + InodeText(entInode) + " AND CAST(" + recMtime + " AS INT64) = " + entMtime
}

// InodeIs is the condition that an entry's inode, the column ent, is the
// inode key holds: key is InodeText made TEXT (CAST(... AS TEXT)), worked
// out once, as of a row read before the entries. The entry's inode is
// cast to text, a cast and a comparison an entry: the text GUFI keeps
// stays as it is, and a non-negative integer of an earlier GUFI's INT64
// column, or of a view of no type over one, prints as InodeText prints
// it. Only a negative entry, a large inode an INT64 column keeps as its
// signed pattern, is compared as InodeText. A bare comparison is not
// enough: a column of no type compares its integers with text as unequal
// (TestInodeJoinEveryForm, entries untyped).
func InodeIs(ent, key string) string {
	return "(CAST(" + ent + " AS TEXT) = " + key + " OR (" + ent + " < 0 AND " + InodeText(ent) + " = " + key + "))"
}
