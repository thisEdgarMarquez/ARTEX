package ragstore

import (
	"strings"
	"testing"
)

func TestChunkMarkdownSplitsByHeading(t *testing.T) {
	content := "# Title\npreamble\n## Summary\nshort summary text\n## Impact\nshort impact text\n"
	chunks := chunkMarkdown(content)
	if len(chunks) != 3 {
		t.Fatalf("chunks = %d, want 3 (preamble + Summary + Impact): %+v", len(chunks), chunks)
	}
	if chunks[0].heading != "" {
		t.Errorf("chunks[0].heading = %q, want empty (preamble before any ##/###)", chunks[0].heading)
	}
	if chunks[1].heading != "Summary" || !strings.Contains(chunks[1].content, "short summary text") {
		t.Errorf("chunks[1] = %+v, want heading Summary", chunks[1])
	}
	if chunks[2].heading != "Impact" || !strings.Contains(chunks[2].content, "short impact text") {
		t.Errorf("chunks[2] = %+v, want heading Impact", chunks[2])
	}
	for i, c := range chunks {
		if c.index != i {
			t.Errorf("chunks[%d].index = %d, want %d", i, c.index, i)
		}
	}
}

func TestChunkMarkdownIgnoresH1(t *testing.T) {
	content := "# Report Title\nbody under the title, no ## section at all\n"
	chunks := chunkMarkdown(content)
	if len(chunks) != 1 || chunks[0].heading != "" {
		t.Fatalf("chunks = %+v, want one chunk with empty heading (H1 is not a split point)", chunks)
	}
}

func TestChunkMarkdownSplitsLongSectionWithOverlap(t *testing.T) {
	words := make([]string, 1000)
	for i := range words {
		words[i] = "word"
	}
	content := "## Steps\n" + strings.Join(words, " ") + "\n"
	chunks := chunkMarkdown(content)
	if len(chunks) < 2 {
		t.Fatalf("chunks = %d, want several sub-chunks for a 1000-word section", len(chunks))
	}
	for _, c := range chunks {
		if c.heading != "Steps" {
			t.Errorf("chunk heading = %q, want Steps on every sub-chunk", c.heading)
		}
		n := len(strings.Fields(c.content))
		if n == 0 || n > targetWords {
			t.Errorf("sub-chunk word count = %d, want 1..%d", n, targetWords)
		}
	}
}

func TestChunkMarkdownEmpty(t *testing.T) {
	if chunks := chunkMarkdown(""); len(chunks) != 0 {
		t.Fatalf("chunkMarkdown(\"\") = %+v, want none", chunks)
	}
	if chunks := chunkMarkdown("   \n\n  "); len(chunks) != 0 {
		t.Fatalf("chunkMarkdown(whitespace) = %+v, want none", chunks)
	}
}
