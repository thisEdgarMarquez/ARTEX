// Package bm25 is a small, dependency-free Okapi BM25 scorer shared by every
// lexical-ranking feature in ARTEX (tool-catalog projection, knowledge-base
// retrieval rerank, ...). It operates on plain strings so it carries no
// knowledge of any particular domain: callers build one "document" string per
// candidate (whatever fields matter for that ranking) and get back one score
// per document, in the same order, higher is more relevant.
package bm25

import (
	"math"
	"strings"
	"unicode"
)

// k1, b are the standard Okapi BM25 constants (term-frequency saturation and
// document-length normalization strength); these values are the common
// defaults and match what ARTEX already used for tool-catalog ranking.
const k1, b = 1.2, 0.75

// Score computes one BM25 score per document for query, IDF computed across
// docs itself (the candidate set), not a corpus-wide statistic. Pure: no I/O,
// no shared state, safe for concurrent use.
func Score(query string, docs []string) ([]float64, error) {
	tf := make([]map[string]int, len(docs))
	lens := make([]float64, len(docs))
	df := map[string]int{}
	var total float64
	for i, d := range docs {
		counts := map[string]int{}
		for _, w := range Tokenize(d) {
			counts[w]++
			lens[i]++
		}
		for w := range counts {
			df[w]++
		}
		tf[i], total = counts, total+lens[i]
	}
	scores := make([]float64, len(docs))
	n := float64(len(docs))
	avg, seen := math.Max(total/math.Max(n, 1), 1), map[string]bool{}
	for _, q := range Tokenize(query) {
		if seen[q] || df[q] == 0 {
			continue
		}
		seen[q] = true
		idf := math.Log(1 + (n-float64(df[q])+0.5)/(float64(df[q])+0.5))
		for i, counts := range tf {
			if f := float64(counts[q]); f > 0 {
				scores[i] += idf * f * (k1 + 1) / (f + k1*(1-b+b*lens[i]/avg))
			}
		}
	}
	return scores, nil
}

// Tokenize lowercases and splits on non-alphanumerics ("sql_injection" → sql, injection).
func Tokenize(s string) []string {
	return strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
}
