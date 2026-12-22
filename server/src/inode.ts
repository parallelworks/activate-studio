/** An inode as GUFI keeps it, the unsigned number as decimal text,
 *  whatever the column holds (internal/gufi/inode.go in the Go server):
 *  GUFI main writes inodes as text, while an index from an earlier GUFI
 *  or an external database written before that holds integers, printed
 *  unsigned here. A join compares this on both sides; a bare comparison
 *  or CAST(inode AS INT64) loses every inode above 2^63-1. */
export const inodeText = (col: string) =>
  `(CASE WHEN ${col} < 0 THEN iif(typeof(${col}) = 'integer', printf('%u', ${col}), CAST(${col} AS TEXT)) ELSE CAST(${col} AS TEXT) END)`

/** A record of GUFI's common external schema matched to its entry. */
export const inodeJoin = (recInode: string, recMtime: string, entInode: string, entMtime: string) =>
  `${inodeText(recInode)} = ${inodeText(entInode)} AND CAST(${recMtime} AS INT64) = ${entMtime}`
