package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go-mongo-docker/newsapi"
)

func verificationFixture() ([]string, map[string]searchParameters, []naturalResult) {
	queries := []string{"Find three cloud computing articles from the past two days.", "Show me two cybersecurity stories from today."}
	searches := []searchParameters{{Topic: "cloud computing", Days: 2, Articles: 3}, {Topic: "cybersecurity", Days: 1, Articles: 2}}
	expected := map[string]searchParameters{queries[0]: searches[0], queries[1]: searches[1]}
	results := []naturalResult{
		{ID: "request_002", Query: queries[1], Search: searches[1], FromAPI: true},
		{ID: "request_001", Query: queries[0], Search: searches[0], Articles: []newsapi.Article{{Title: "An excerpt", URL: "https://news.example/story"}}, Summary: "A supported excerpt summary.", Sources: []string{"https://news.example/story"}},
	}
	return queries, expected, results
}

func encodeVerificationResults(results []naturalResult) string {
	var buffer bytes.Buffer
	for _, result := range results {
		json.NewEncoder(&buffer).Encode(result)
	}
	return buffer.String()
}

func TestLiveResultAssertions(t *testing.T) {
	for _, test := range []struct {
		name   string
		change func([]naturalResult) []naturalResult
	}{
		{"missing", func(r []naturalResult) []naturalResult { return r[:1] }},
		{"duplicate", func(r []naturalResult) []naturalResult { return append(r, r[0]) }},
		{"unknown ID", func(r []naturalResult) []naturalResult { r[1].ID = "request_099"; return r }},
		{"wrong query", func(r []naturalResult) []naturalResult { r[1].Query = "other"; return r }},
		{"wrong topic", func(r []naturalResult) []naturalResult { r[1].Search.Topic = "other"; return r }},
		{"wrong count", func(r []naturalResult) []naturalResult { r[1].Search.Articles = 2; return r }},
		{"invalid days", func(r []naturalResult) []naturalResult { r[1].Search.Days = 31; return r }},
		{"request error", func(r []naturalResult) []naturalResult { r[1].Error = "failed"; return r }},
		{"clarification", func(r []naturalResult) []naturalResult { r[1].Search.Clarification = "Which ranking?"; return r }},
		{"too many articles", func(r []naturalResult) []naturalResult {
			r[1].Articles = append(r[1].Articles, r[1].Articles[0], r[1].Articles[0], r[1].Articles[0])
			return r
		}},
		{"invented source", func(r []naturalResult) []naturalResult {
			r[1].Sources = []string{"https://invented.example/story"}
			return r
		}},
		{"duplicate source", func(r []naturalResult) []naturalResult {
			r[1].Sources = append(r[1].Sources, r[1].Sources[0])
			return r
		}},
		{"invalid URL", func(r []naturalResult) []naturalResult { r[1].Articles[0].URL = "file:///tmp/article"; return r }},
		{"missing summary", func(r []naturalResult) []naturalResult { r[1].Summary = ""; return r }},
		{"missing sources", func(r []naturalResult) []naturalResult { r[1].Sources = nil; return r }},
		{"empty result summary", func(r []naturalResult) []naturalResult { r[0].Summary = "Invented"; return r }},
	} {
		t.Run(test.name, func(t *testing.T) {
			queries, expected, results := verificationFixture()
			if err := verifyLiveResults(strings.NewReader(encodeVerificationResults(test.change(results))), queries, expected); err == nil {
				t.Fatal("accepted invalid live results")
			}
		})
	}
	queries, expected, results := verificationFixture()
	if err := verifyLiveResults(strings.NewReader("\xef\xbb\xbf"+encodeVerificationResults(results)), queries, expected); err != nil {
		t.Fatalf("reordered results with a cache hit, fewer matches, and empty results should pass: %v", err)
	}
	for _, data := range []string{"", "not JSON", "{}", "null", encodeVerificationResults(results) + "unexpected log line\n", strings.Replace(encodeVerificationResults(results), `"from_api":true`, `"from_api":null`, 1)} {
		if err := verifyLiveResults(strings.NewReader(data), queries, expected); err == nil {
			t.Errorf("accepted malformed result stream %q", data)
		}
	}
	delete(expected, queries[0])
	if err := verifyLiveResults(strings.NewReader(encodeVerificationResults(results)), queries, expected); err == nil {
		t.Fatal("accepted a query without an expectation")
	}
}

func TestVerifyResultsCLIRequiresNoServices(t *testing.T) {
	queries, _, results := verificationFixture()
	dir := t.TempDir()
	queryPath := filepath.Join(dir, "queries.json")
	resultPath := filepath.Join(dir, "results.jsonl")
	queryData, _ := json.Marshal(queries)
	if err := os.WriteFile(queryPath, queryData, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(resultPath, []byte(encodeVerificationResults(results)), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OLLAMA_BASE_URL", "not a URL")
	t.Setenv("NEWSAPI_TIMEOUT", "invalid")
	args := []string{"-queries", queryPath, "-verify-results", resultPath}
	if err := runApp(args); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(resultPath, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := runApp(args); err == nil {
		t.Fatal("invalid results did not fail the CLI")
	}
}
