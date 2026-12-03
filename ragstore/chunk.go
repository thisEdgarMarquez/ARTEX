package ragstore

import (
	"regexp"
	"strings"
)

// targetWords/overlapWords bound each sub-chunk of a long markdown section:
// large enough to keep a PoC/payload together, small enough that a BM25
// rerank over its content stays focused. Measured in words, not tokens — a
// good-enough proxy that needs no tokenizer dependency here.
const (
	targetWords  = 400
	overlapWords = 60
)

// chunk is one retrievable unit of a knowledge item: markdown-aware (split on
// headers first, so "Impact" and "Remediation" never bleed into one chunk),
// then size-bounded with overlap so a long section still yields several
// chunks without cutting a PoC/payload in half.
type chunk struct {
	index   int
	heading string
	content string
}

// markdownHeadingRE matches an ATX heading line (## Impact, ### Step 1, ...).
// H1 is deliberately excluded: it is almost always the report's own title,
// already carried as Item.Title, not a section worth repeating per chunk.
var markdownHeadingRE = regexp.MustCompile(`(?m)^(#{2,6})[ \t]+(.+?)[ \t]*$`)

// chunkMarkdown splits content into chunks: first by header, preserving the
// semantic units a pentest report already has (Summary/Repro/Impact/
// Remediation), then by size within a section. Empty content yields no chunks.
func chunkMarkdown(content string) []chunk {
	sections := splitByHeading(content)
	var out []chunk
	idx := 0
	for _, sec := range sections {
		for _, part := range splitBySize(sec.body, targetWords, overlapWords) {
			if strings.TrimSpace(part) == "" {
				continue
			}
			out = append(out, chunk{index: idx, heading: sec.heading, content: strings.TrimSpace(part)})
			idx++
		}
	}
	return out
}

type section struct {
	heading string
	body    string
}

// splitByHeading breaks content at each ## / ### / ... heading. Text before
// the first heading (if any) becomes a section with an empty heading.
func splitByHeading(content string) []section {
	locs := markdownHeadingRE.FindAllStringSubmatchIndex(content, -1)
	if len(locs) == 0 {
		return []section{{heading: "", body: content}}
	}
	var out []section
	if locs[0][0] > 0 {
		out = append(out, section{heading: "", body: content[:locs[0][0]]})
	}
	for i, loc := range locs {
		heading := content[loc[4]:loc[5]]
		bodyStart := loc[1]
		bodyEnd := len(content)
		if i+1 < len(locs) {
			bodyEnd = locs[i+1][0]
		}
		out = append(out, section{heading: strings.TrimSpace(heading), body: content[bodyStart:bodyEnd]})
	}
	return out
}

// splitBySize further splits body into word windows of size target with the
// given overlap, so a window never starts past where the previous one ended
// minus the overlap. A body at or under target yields exactly one window.
func splitBySize(body string, target, overlap int) []string {
	words := strings.Fields(body)
	if len(words) <= target {
		return []string{body}
	}
	step := target - overlap
	if step <= 0 {
		step = target
	}
	var out []string
	for start := 0; start < len(words); start += step {
		end := min(start+target, len(words))
		out = append(out, strings.Join(words[start:end], " "))
		if end == len(words) {
			break
		}
	}
	return out
}
