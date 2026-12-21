package synchash

import (
	"bytes"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"
)

const (
	DigestMaxFiles      = 4096
	DigestMaxFileBytes  = 1 << 20
	DigestMaxTotalBytes = 4 << 20
	DigestMaxPathBytes  = 255

	digestAutopilotRel = "autopilot.rules"
)

var digestRelPathRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*(/[A-Za-z0-9][A-Za-z0-9._-]*)*\.rules$`)

type File struct {
	Path    string
	Content []byte
}

func DigestFiles(files []File) (string, error) {
	if len(files) > DigestMaxFiles {
		return "", syncError(CodeSizeLimit, "rule set exceeds the file-count limit")
	}
	if err := checkDigestPaths(files); err != nil {
		return "", err
	}

	sorted := digestSortedFiles(files)
	if len(sorted) == 0 {
		return "", syncError(CodeEmptyCorpus, "rule set has no rule sources")
	}

	entries, blobs, err := digestInputs(sorted)
	if err != nil {
		return "", err
	}

	corpus, err := validateCorpusWithLimit(entries, blobs, DigestMaxTotalBytes)
	if err != nil {
		return "", typedOrSyncError(err, CodeExecError, "rule set validation failed")
	}
	return OutputPrefix + hashCorpus(corpus), nil
}

func checkDigestPaths(files []File) error {
	seenFold := make(map[string]struct{}, len(files))
	for _, f := range files {
		if len(f.Path) > DigestMaxPathBytes || !digestRelPathRe.MatchString(f.Path) {
			return syncError(CodeInvalidPath, "rule set path is not an accepted relative path")
		}
		fold := strings.ToLower(f.Path)
		if _, dup := seenFold[fold]; dup {
			return syncError(CodeDuplicatePath, "rule set contains a duplicate path")
		}
		seenFold[fold] = struct{}{}
	}
	return nil
}

func digestSortedFiles(files []File) []File {
	sorted := make([]File, 0, len(files))
	for _, f := range files {
		if f.Path != digestAutopilotRel {
			sorted = append(sorted, f)
		}
	}
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Path < sorted[j].Path })
	return sorted
}

func digestInputs(sorted []File) ([]treeEntry, []blobData, error) {
	entries := make([]treeEntry, 0, len(sorted))
	blobs := make([]blobData, 0, len(sorted))
	total := 0
	for _, f := range sorted {
		if !utf8.Valid(f.Content) || bytes.IndexByte(f.Content, 0) >= 0 {
			return nil, nil, syncError(CodeInvalidUTF8, "rule source is not valid UTF-8 text")
		}
		normalized := bytes.ReplaceAll(f.Content, []byte("\r\n"), []byte("\n"))
		if len(normalized) > DigestMaxFileBytes {
			return nil, nil, syncError(CodeSizeLimit, "rule source exceeds the per-file limit")
		}
		total += len(normalized)
		if total > DigestMaxTotalBytes {
			return nil, nil, syncError(CodeSizeLimit, "rule set exceeds the total size limit")
		}
		entries = append(entries, treeEntry{
			mode: "100644", typ: "blob", size: uint64(len(normalized)),
			path: policyPrefix + f.Path,
		})
		blobs = append(blobs, blobData{rawSize: uint64(len(normalized)), source: normalized})
	}
	return entries, blobs, nil
}
