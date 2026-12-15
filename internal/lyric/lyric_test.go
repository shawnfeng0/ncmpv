package lyric

import (
	"testing"
	"time"
)

func TestParseAndMerge(t *testing.T) {
	orig := "[00:12.34]hello\n[00:15.00]world\n[ar:artist]\n"
	trans := "[00:12.34]你好\n[00:15.00]世界\n"
	lines := Merge(orig, trans)
	if len(lines) != 2 {
		t.Fatalf("got %d lines, want 2", len(lines))
	}
	if lines[0].Text != "hello" || lines[0].Translation != "你好" {
		t.Fatalf("unexpected first line: %+v", lines[0])
	}
	if lines[1].Text != "world" || lines[1].Translation != "世界" {
		t.Fatalf("unexpected second line: %+v", lines[1])
	}
	if lines[0].Time != 12*time.Second+340*time.Millisecond {
		t.Fatalf("unexpected timestamp: %v", lines[0].Time)
	}
}

func TestCurrent(t *testing.T) {
	lines := Merge("[00:01]a\n[00:05]b\n", "")
	if _, ok := Current(lines, 500*time.Millisecond); ok {
		t.Fatal("expected no lyric before the first line")
	}
	line, ok := Current(lines, 6*time.Second)
	if !ok || line.Text != "b" {
		t.Fatalf("got %+v, %v", line, ok)
	}
}

func TestFormatTime(t *testing.T) {
	if got := FormatTime(75 * time.Second); got != "1:15" {
		t.Fatalf("got %q, want 1:15", got)
	}
}
