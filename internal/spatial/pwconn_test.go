package spatial

import (
	"strings"
	"testing"
)

func TestSetParamCommandIsWellFormed(t *testing.T) {
	got := SetParamCommand(88, []Gain{
		{Control: "m000:Gain 1", Value: 0.5},
		{Control: "m090:Gain 2", Value: 0},
	})
	want := `set-param 88 Props { params = [ "m000:Gain 1" 0.500000 "m090:Gain 2" 0.000000 ] }` + "\n"
	if got != want {
		t.Errorf("command mismatch:\n got %q\nwant %q", got, want)
	}
	// Control names contain a space, so unquoted names would be parsed as
	// separate tokens and the command silently ignored.
	if !strings.Contains(got, `"m000:Gain 1"`) {
		t.Error("control names must stay quoted")
	}
	if !strings.HasSuffix(got, "\n") {
		t.Error("command must end with a newline or pw-cli will not act on it")
	}
}

func TestParseAzimuthsReadsBankFromGraph(t *testing.T) {
	props := `
        String "m000:Gain 1"
        Float 1.000000
        String "m015:Gain 1"
        Float 0.000000
        String "m345:Gain 2"
        Float 0.000000
        String "unrelated:Control"
`
	az := parseAzimuths(props)
	if len(az) != 3 || az[0] != 0 || az[1] != 15 || az[2] != 345 {
		t.Errorf("got %v, want [0 15 345]", az)
	}
}

func TestParseAzimuthsIgnoresNonGraphProps(t *testing.T) {
	if az := parseAzimuths(`String "volume" Float 1.0`); len(az) != 0 {
		t.Errorf("a node with no mixer controls must yield nothing, got %v", az)
	}
}

func TestParseAzimuthsDeduplicates(t *testing.T) {
	// Both gain slots exist per direction; the bank must not be double counted.
	props := `"m030:Gain 1" "m030:Gain 2" "m045:Gain 1" "m045:Gain 2"`
	if az := parseAzimuths(props); len(az) != 2 {
		t.Errorf("got %v, want 2 distinct directions", az)
	}
}
