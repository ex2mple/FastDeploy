package version

import "testing"

func TestBuildIncludesVersionMetadata(t *testing.T) {
	oldVersion, oldCommit, oldBuilt := Version, Commit, Built
	defer func() {
		Version, Commit, Built = oldVersion, oldCommit, oldBuilt
	}()

	Version = "v1.2.3"
	Commit = "abc1234"
	Built = "2026-06-25T12:00:00Z"

	got := Build()
	want := "version=v1.2.3 commit=abc1234 built=2026-06-25T12:00:00Z"
	if got != want {
		t.Fatalf("Build() = %q, want %q", got, want)
	}
}
