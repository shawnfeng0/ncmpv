// Package lyric parses LRC lyrics and tracks the current line.
package lyric

import (
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

var tagRe = regexp.MustCompile(`\[(\d{1,3}):(\d{1,2}(?:[.:]\d{1,3})?)\]`)

// Line is a timestamped lyric line.
type Line struct {
	Time time.Duration
	Text string
}

// Parse converts an LRC document into sorted lines.
func Parse(s string) []Line {
	var lines []Line
	for _, raw := range strings.Split(s, "\n") {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		matches := tagRe.FindAllStringSubmatch(raw, -1)
		if len(matches) == 0 {
			continue
		}
		text := strings.TrimSpace(tagRe.ReplaceAllString(raw, ""))
		if text == "" {
			continue
		}
		for _, m := range matches {
			min, _ := strconv.Atoi(m[1])
			secStr := strings.Replace(m[2], ":", ".", 1)
			sec, _ := strconv.ParseFloat(secStr, 64)
			lines = append(lines, Line{
				Time: time.Duration(min)*time.Minute + time.Duration(sec*float64(time.Second)),
				Text: text,
			})
		}
	}
	sort.SliceStable(lines, func(i, j int) bool { return lines[i].Time < lines[j].Time })
	return lines
}

// Merge joins original and translated lyrics by timestamp. The result keeps
// the original lines and adds the translation to each matching line.
type MergedLine struct {
	Line
	Translation string
}

// Merge combines original and translated LRC documents.
func Merge(original, translated string) []MergedLine {
	orig := Parse(original)
	trans := Parse(translated)
	byTime := make(map[time.Duration]string, len(trans))
	for _, l := range trans {
		byTime[l.Time] = l.Text
	}
	out := make([]MergedLine, 0, len(orig))
	for _, l := range orig {
		out = append(out, MergedLine{Line: l, Translation: byTime[l.Time]})
	}
	return out
}

// Index returns the index of the line active at position, or -1.
func Index(lines []MergedLine, position time.Duration) int {
	if len(lines) == 0 {
		return -1
	}
	return sort.Search(len(lines), func(i int) bool { return lines[i].Time > position }) - 1
}

// Current returns the line active at position.
func Current(lines []MergedLine, position time.Duration) (MergedLine, bool) {
	idx := Index(lines, position)
	if idx < 0 {
		return MergedLine{}, false
	}
	return lines[idx], true
}

// FormatTime renders a duration as mm:ss.
func FormatTime(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	return strconv.Itoa(int(d.Minutes())) + ":" + pad2(int(d.Seconds())%60)
}

func pad2(n int) string {
	if n < 10 {
		return "0" + strconv.Itoa(n)
	}
	return strconv.Itoa(n)
}
