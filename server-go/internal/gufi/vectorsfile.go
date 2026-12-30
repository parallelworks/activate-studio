package gufi

import (
	"encoding/hex"
	"regexp"
	"strings"
)

// VectorRow is a query vector as the walk's tables qv (by pattern) and qm
// (by kind) hold it.
type VectorRow struct {
	Key string
	Vec []byte
}

// VectorsDB is the name a walk's vectors file is attached under in -I.
const VectorsDB = "studio_v"

var (
	qvInsert = regexp.MustCompile(`INSERT INTO qv SELECT column1, X'([0-9A-Fa-f]*)' FROM \(VALUES ((?:\('(?:[^']|'')*'\)(?:, )?)+)\); ?`)
	qvValue  = regexp.MustCompile(`\('((?:[^']|'')*)'\)`)
	qmInsert = regexp.MustCompile(`INSERT INTO qm VALUES \('((?:[^']|'')*)', X'([0-9A-Fa-f]*)'\); ?`)
)

// VectorsFromFile is args, a walk's gufi_query arguments as OnePassStages
// makes them, with the query vectors that -I writes into its tables qv and
// qm read from a SQLite file instead: -I attaches the file at place (a
// path as SQL quotes it), copies its tables qv (pat, qe) and qm (k, qe)
// and detaches it. Nothing else changes. It returns the rows the file must
// hold, and false where -I writes no vector.
func VectorsFromFile(args []string, place string) (out []string, qv, qm []VectorRow, ok bool) {
	out = append([]string(nil), args...)
	for i := 0; i+1 < len(out); i++ {
		if out[i] != "-I" {
			continue
		}
		init := out[i+1]
		for _, m := range qvInsert.FindAllStringSubmatch(init, -1) {
			b, err := hex.DecodeString(m[1])
			if err != nil {
				return args, nil, nil, false
			}
			for _, p := range qvValue.FindAllStringSubmatch(m[2], -1) {
				qv = append(qv, VectorRow{Key: strings.ReplaceAll(p[1], "''", "'"), Vec: b})
			}
		}
		for _, m := range qmInsert.FindAllStringSubmatch(init, -1) {
			b, err := hex.DecodeString(m[2])
			if err != nil {
				return args, nil, nil, false
			}
			qm = append(qm, VectorRow{Key: strings.ReplaceAll(m[1], "''", "'"), Vec: b})
		}
		if len(qv) == 0 && len(qm) == 0 {
			return args, nil, nil, false
		}
		init = qmInsert.ReplaceAllString(qvInsert.ReplaceAllString(init, ""), "")
		load := "ATTACH '" + place + "' AS " + VectorsDB + ";"
		if len(qv) > 0 {
			load += " INSERT INTO qv SELECT pat, qe FROM " + VectorsDB + ".qv;"
		}
		if len(qm) > 0 {
			load += " INSERT INTO qm SELECT k, qe FROM " + VectorsDB + ".qm;"
		}
		out[i+1] = strings.TrimRight(init, " ") + " " + load + " DETACH DATABASE " + VectorsDB + ";"
		return out, qv, qm, true
	}
	return args, nil, nil, false
}
