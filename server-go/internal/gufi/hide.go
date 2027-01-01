package gufi

import (
	"encoding/hex"
	"regexp"
	"strconv"
	"strings"
)

// HiddenDB is the name the values of a hidden query are attached under.
const HiddenDB = "studio_q"

// HiddenPlace stands in the SQL for the path of the values' file, which is
// made where the query runs: the command there puts the path in.
const HiddenPlace = "@STUDIO_Q@"

// HiddenValue is a literal taken out of a query's SQL: text, or a blob
// (X'..').
type HiddenValue struct {
	Text   string
	Blob   []byte
	IsBlob bool
}

// sqlArgs is how many SQL statements follow each of gufi_query's options
// that take SQL; valued is how many other values follow the options that
// take them. Others take none.
var (
	sqlArgs = map[string][]bool{
		"-I": {true}, "-T": {true}, "-S": {true}, "-E": {true}, "-J": {true}, "-K": {true}, "-G": {true}, "-F": {true},
		"--setup-res-col-types": {true}, "--global-db": {true, true},
		"--internal-copy": {true, true}, "--external-copy": {false, true},
		"-Q": {false, false, false, false}, "--external-attach": {false, false, false, false},
	}
	valued = map[string]bool{
		"-n": true, "--threads": true, "-d": true, "--delim": true, "-p": true, "--path": true, "--path-list": true,
		"-o": true, "--output-file": true, "-O": true, "--output-db": true, "--min-level": true, "--max-level": true,
		"--skip-file": true, "--no-print-errno": true, "--newline": true, "--output-buffer-size": true,
		"--target-memory": true, "--swap-prefix": true, "--plugin": true, "-a": true,
	}
)

// HideValues is args, gufi_query's options, with every literal of its SQL
// (text and blobs) read from a table of values in place of being written
// out: the words and paths a person reads by, which every account on a host
// can read in a command's arguments. The values are returned in order,
// for (SELECT v FROM studio_q.p WHERE k = n), n from 1; the table is
// attached at the start of -I and of -K, from HiddenPlace. Literals where
// SQLite takes no expression stay: in a CREATE statement before its
// SELECT, in a PRAGMA, after AS, and a file ATTACH names. Arguments after the options (the
// trees) are kept as they are.
func HideValues(args []string) (out []string, values []HiddenValue) {
	out = make([]string, 0, len(args)+2)
	hide := func(sql string) string {
		s, v := hideSQL(sql, len(values))
		values = append(values, v...)
		return s
	}
	attach := "ATTACH '" + HiddenPlace + "' AS " + HiddenDB + "; "
	sawI := false
	for i := 0; i < len(args); i++ {
		a := args[i]
		out = append(out, a)
		if kinds, ok := sqlArgs[a]; ok {
			for _, isSQL := range kinds {
				if i+1 >= len(args) {
					break
				}
				i++
				v := args[i]
				if isSQL {
					v = hide(v)
					switch a {
					case "-I":
						v, sawI = attach+v, true
					case "-K":
						v = attach + v
					}
				}
				out = append(out, v)
			}
			continue
		}
		if valued[a] && i+1 < len(args) {
			i++
			out = append(out, args[i])
		}
	}
	if !sawI {
		// Options first: the trees stay last.
		out = append([]string{"-I", attach}, out...)
	}
	return out, values
}

// HiddenLookup is the expression that reads value n (from 1).
func HiddenLookup(n int) string {
	return "(SELECT v FROM " + HiddenDB + ".p WHERE k = " + strconv.Itoa(n) + ")"
}

// inLookups is an IN list of two or more lookups, as hideSQL writes them.
var inLookups = regexp.MustCompile(`IN \(\(SELECT v FROM ` + HiddenDB + `\.p WHERE k = (\d+)\)((?:, \(SELECT v FROM ` + HiddenDB + `\.p WHERE k = \d+\))+)\)`)

var lookupNumber = regexp.MustCompile(`k = (\d+)\)`)

// rangedLists is sql with each IN list of consecutive lookups made one
// lookup of their range: a list of thousands of paths (a label condition)
// is then a few dozen bytes on the command line, whose arguments Linux
// limits to 128 KiB each.
func rangedLists(sql string) string {
	return inLookups.ReplaceAllStringFunc(sql, func(m string) string {
		ns := lookupNumber.FindAllStringSubmatch(m, -1)
		first, _ := strconv.Atoi(ns[0][1])
		for i, x := range ns {
			if n, _ := strconv.Atoi(x[1]); n != first+i {
				return m
			}
		}
		return "IN (SELECT v FROM " + HiddenDB + ".p WHERE k BETWEEN " + strconv.Itoa(first) + " AND " + strconv.Itoa(first+len(ns)-1) + ")"
	})
}

// hideSQL is sql with its literals replaced by lookups numbered after
// base, and the literals; an IN list of literals is one lookup of their
// range (rangedLists).
func hideSQL(sql string, base int) (string, []HiddenValue) {
	out, vals := hideEach(sql, base)
	return rangedLists(out), vals
}

func hideEach(sql string, base int) (string, []HiddenValue) {
	var b strings.Builder
	var vals []HiddenValue
	stmtStart := true
	first := "" // the statement's first word, upper case
	sawSelect := false
	prevWord := "" // the last word outside literals, upper case
	i := 0
	n := len(sql)
	word := func(j int) (string, int) {
		k := j
		for k < n && (isIdent(sql[k])) {
			k++
		}
		return sql[j:k], k
	}
	for i < n {
		c := sql[i]
		switch {
		case c == ';':
			b.WriteByte(c)
			i++
			stmtStart, first, sawSelect, prevWord = true, "", false, ""
			continue
		case c == '-' && i+1 < n && sql[i+1] == '-':
			j := strings.IndexByte(sql[i:], '\n')
			if j < 0 {
				j = n - i
			}
			b.WriteString(sql[i : i+j])
			i += j
			continue
		case c == '/' && i+1 < n && sql[i+1] == '*':
			j := strings.Index(sql[i+2:], "*/")
			end := n
			if j >= 0 {
				end = i + 2 + j + 2
			}
			b.WriteString(sql[i:end])
			i = end
			continue
		case c == '"' || c == '`' || c == '[':
			closer := c
			if c == '[' {
				closer = ']'
			}
			j := i + 1
			for j < n {
				if sql[j] == closer {
					if closer != ']' && j+1 < n && sql[j+1] == closer {
						j += 2
						continue
					}
					break
				}
				j++
			}
			end := min(j+1, n)
			b.WriteString(sql[i:end])
			i = end
			prevWord = ""
			continue
		case c == '\'' || ((c == 'x' || c == 'X') && i+1 < n && sql[i+1] == '\'' && (i == 0 || !isIdent(sql[i-1]))):
			blob := c != '\''
			start := i
			if blob {
				i++
			}
			j := i + 1
			var lit strings.Builder
			for j < n {
				if sql[j] == '\'' {
					if j+1 < n && sql[j+1] == '\'' {
						lit.WriteByte('\'')
						j += 2
						continue
					}
					break
				}
				lit.WriteByte(sql[j])
				j++
			}
			end := min(j+1, n)
			keep := first == "PRAGMA" || (first == "CREATE" && !sawSelect) || prevWord == "AS" || prevWord == "ATTACH"
			if keep {
				b.WriteString(sql[start:end])
			} else {
				v := HiddenValue{Text: lit.String()}
				if blob {
					raw, err := hex.DecodeString(lit.String())
					if err != nil {
						b.WriteString(sql[start:end])
						i = end
						prevWord = ""
						continue
					}
					v = HiddenValue{Blob: raw, IsBlob: true}
				}
				vals = append(vals, v)
				b.WriteString(HiddenLookup(base + len(vals)))
			}
			i = end
			prevWord = ""
			stmtStart = false
			continue
		case isIdent(c) && (i == 0 || !isIdent(sql[i-1])):
			w, k := word(i)
			u := strings.ToUpper(w)
			if stmtStart {
				first, stmtStart = u, false
			}
			if u == "SELECT" {
				sawSelect = true
			}
			prevWord = u
			b.WriteString(w)
			i = k
			continue
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
		default:
			prevWord = ""
		}
		b.WriteByte(c)
		i++
	}
	return b.String(), vals
}

func isIdent(c byte) bool {
	return c == '_' || c == '$' || (c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c >= 0x80
}
