package changelog

import (
	_ "embed"
	"errors"
	"regexp"
	"strings"
)

const DefaultLimit = 10

var (
	entryHeadingRE   = regexp.MustCompile(`^##\s+\[([^\]]+)\]\s*(?:-|–|—)\s*(\d{4}-\d{2}-\d{2})\s*$`)
	sectionHeadingRE = regexp.MustCompile(`^###\s+(.+?)\s*$`)

	ErrNoEntries = errors.New("changelog: no entries found")
)

//go:embed CHANGELOG.md
var embedded []byte

type Section struct {
	Title string `json:"title"`
	Body  string `json:"body"`
}

type Entry struct {
	Version  string    `json:"version"`
	Date     string    `json:"date"`
	Body     string    `json:"body"`
	Sections []Section `json:"sections"`
}

func Parse(data []byte) ([]Entry, error) {
	text := normalizeNewlines(string(data))
	lines := strings.Split(text, "\n")

	entries := make([]Entry, 0, 16)
	var current *Entry
	bodyLines := make([]string, 0, 64)

	flush := func() {
		if current == nil {
			return
		}
		current.Body, current.Sections = parseBody(strings.Join(bodyLines, "\n"))
		entries = append(entries, *current)
		current = nil
		bodyLines = bodyLines[:0]
	}

	for _, line := range lines {
		match := entryHeadingRE.FindStringSubmatch(line)
		if match != nil {
			flush()
			current = &Entry{Version: strings.TrimSpace(match[1]), Date: match[2]}
			continue
		}
		if current != nil {
			bodyLines = append(bodyLines, line)
		}
	}
	flush()

	if len(entries) == 0 {
		return nil, ErrNoEntries
	}
	return entries, nil
}

func Recent(limit int) ([]Entry, error) {
	entries, err := Parse(embedded)
	if err != nil {
		return nil, err
	}
	if limit <= 0 || limit >= len(entries) {
		return entries, nil
	}
	return entries[:limit], nil
}

func parseBody(raw string) (string, []Section) {
	body := trimBlankLines(raw)
	if body == "" {
		return "", nil
	}

	lines := strings.Split(body, "\n")
	intro := make([]string, 0, len(lines))
	sections := make([]Section, 0, 8)
	var current *Section
	sectionLines := make([]string, 0, 16)

	flushSection := func() {
		if current == nil {
			return
		}
		current.Body = trimBlankLines(strings.Join(sectionLines, "\n"))
		sections = append(sections, *current)
		current = nil
		sectionLines = sectionLines[:0]
	}

	for _, line := range lines {
		match := sectionHeadingRE.FindStringSubmatch(line)
		if match != nil {
			flushSection()
			current = &Section{Title: strings.TrimSpace(match[1])}
			continue
		}
		if current == nil {
			intro = append(intro, line)
		} else {
			sectionLines = append(sectionLines, line)
		}
	}
	flushSection()

	return trimBlankLines(strings.Join(intro, "\n")), sections
}

func normalizeNewlines(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	return strings.ReplaceAll(s, "\r", "\n")
}

func trimBlankLines(s string) string {
	if s == "" {
		return ""
	}
	lines := strings.Split(s, "\n")
	start := 0
	for start < len(lines) && strings.TrimSpace(lines[start]) == "" {
		start++
	}
	end := len(lines)
	for end > start && strings.TrimSpace(lines[end-1]) == "" {
		end--
	}
	if start >= end {
		return ""
	}
	return strings.Join(lines[start:end], "\n")
}
