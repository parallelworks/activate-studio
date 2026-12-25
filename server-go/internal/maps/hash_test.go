package maps

import (
	"database/sql"
	"strconv"
	"testing"

	_ "modernc.org/sqlite"
)

// The SQL hash a remote map samples files by is FileHash, for an inode
// kept as text (GUFI) or as an integer (an earlier GUFI's INT64 entries),
// small or above 2^63-1. Inodes above 2^63-1 hash apart, where a CAST
// of the text made them all 2^63-1 and so one hash.
func TestHashSQLIsFileHash(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, n := range []uint64{0, 1, 5000, 123456789, 1<<40 + 3, 999999999, 1000000000, 9223372036854775807, 9223372036854775808, 18446744073709551614, 18446744073709551615} {
		for _, v := range []any{strconv.FormatUint(n, 10), int64(n)} {
			var got int64
			if err := db.QueryRow("SELECT "+hashSQL("?1"), v).Scan(&got); err != nil {
				t.Fatal(err)
			}
			if want := FileHash(n); got != want {
				t.Errorf("inode %d as %T: SQL %d, FileHash %d", n, v, got, want)
			}
		}
	}
	if FileHash(18446744073709551615) == FileHash(18446744073709551614) || FileHash(18446744073709551615) == FileHash(9223372036854775808) {
		t.Error("inodes above 2^63-1 hash alike")
	}
}
