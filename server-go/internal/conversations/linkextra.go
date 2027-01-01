package conversations

import "reflect"

// A piko link keeps the fields it does not know (PWCodeLink.Extra), as a
// conversation and a message do: a field a later version adds survives
// this version's rewrite of the file.

type pwcodeLinkFields PWCodeLink

// pwcodeLinkKeys is every key PWCodeLink reads and writes, from its tags.
var pwcodeLinkKeys = tagKeys(reflect.TypeOf(pwcodeLinkFields{}))

// MarshalJSON writes the fields in their declared order over the stored
// link (UnmarshalJSON, in modelnote.go, keeps its other fields).
func (l PWCodeLink) MarshalJSON() ([]byte, error) {
	return marshalWith(l.Extra, pwcodeLinkFields(l))
}
