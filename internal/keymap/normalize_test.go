package keymap

import (
	"reflect"
	"testing"
)

func TestNormalizeLHS(t *testing.T) {
	spaceLeaders := LeaderConfig{Leader: " ", LocalLeader: "\\"}
	tests := []struct {
		name    string
		lhs     string
		leaders LeaderConfig
		want    string
	}{
		{"leader case", "<Leader>ff", spaceLeaders, "<leader>ff"},
		{"space to leader", "<Space>ff", spaceLeaders, "<leader>ff"},
		{"literal space to leader", " ff", spaceLeaders, "<leader>ff"},
		{"localleader backslash", "\\r", spaceLeaders, "<localleader>r"},
		{"ctrl modifier", "<C-S-P>", spaceLeaders, "<c-s-p>"},
		{"alt equals meta", "<A-j>", spaceLeaders, "<m-j>"},
		{"enter to cr", "<Return>", spaceLeaders, "<cr>"},
		{"preserve bare uppercase", "G", spaceLeaders, "G"},
		{"preserve bare lowercase", "gd", spaceLeaders, "gd"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := NormalizeLHS(tc.lhs, tc.leaders)
			if got != tc.want {
				t.Fatalf("NormalizeLHS(%q) = %q, want %q", tc.lhs, got, tc.want)
			}
		})
	}
}

func TestExpandModes(t *testing.T) {
	got := ExpandModes([]string{"nv", "x", "n"})
	want := []string{"n", "v", "x"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ExpandModes = %v, want %v", got, want)
	}
}
