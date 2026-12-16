package ort

import (
	"os"
	"slices"
	"testing"
)

func TestSmoke(t *testing.T) {
	lib, model := os.Getenv("ORT_LIB"), os.Getenv("ORT_MODEL")
	if lib == "" {
		t.Skip()
	}
	r, err := Load(lib)
	if err != nil {
		t.Fatal(err)
	}
	var first []float32
	for _, o := range []SessionOptions{{IntraOpThreads: 1}, {IntraOpThreads: 2, NoSpinning: true}} {
		s, err := r.NewSession(model, o)
		if err != nil {
			t.Fatal(o, err)
		}
		t.Log(r.Version(), s.Inputs(), s.Outputs())
		ids := []int64{101, 7592, 2088, 102}
		out, shape, err := s.RunFloat([]Int64Input{
			{"input_ids", []int64{1, 4}, ids},
			{"attention_mask", []int64{1, 4}, []int64{1, 1, 1, 1}},
			{"token_type_ids", []int64{1, 4}, []int64{0, 0, 0, 0}},
		}, s.Outputs()[0])
		s.Close()
		if err != nil {
			t.Fatal(o, err)
		}
		t.Log(o, shape, out[:4])
		if first == nil {
			first = out
		} else if !slices.Equal(first, out) {
			t.Fatalf("%+v answered differently from one spinning thread", o)
		}
	}
}
