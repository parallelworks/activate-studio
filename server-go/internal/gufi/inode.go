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
func InodeText(col string) string {
	return fmt.Sprintf("(CASE WHEN typeof(%s) = 'integer' THEN printf('%%u', %s) ELSE CAST(%s AS TEXT) END)", col, col, col)
}

// InodeJoin is the condition that matches a record of GUFI's common
// external database schema to its entry: inode as unsigned text, mtime
// as an integer. rec and ent are column references (x.inode, e.inode).
func InodeJoin(recInode, recMtime, entInode, entMtime string) string {
	return InodeText(recInode) + " = " + InodeText(entInode) + " AND CAST(" + recMtime + " AS INT64) = " + entMtime
}
