package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"os"
	"strings"
)

func verifyResultsFile(queryPath, resultPath, acceptancePath string) error {
	queries, err := readNaturalInput("", queryPath)
	if err != nil {
		return err
	}
	data, err := os.ReadFile(acceptancePath)
	if err != nil {
		return err
	}
	var acceptance struct {
		Cases []struct {
			Query  string           `json:"query"`
			Search searchParameters `json:"expected_search"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(data, &acceptance); err != nil {
		return fmt.Errorf("decode acceptance cases: %w", err)
	}
	expected := make(map[string]searchParameters)
	for _, entry := range acceptance.Cases {
		if _, exists := expected[entry.Query]; exists {
			return fmt.Errorf("duplicate acceptance query: %s", entry.Query)
		}
		expected[entry.Query] = entry.Search
	}
	file, err := os.Open(resultPath)
	if err != nil {
		return err
	}
	defer file.Close()
	if err := verifyLiveResults(file, queries, expected); err != nil {
		return err
	}
	fmt.Printf("Verified %d request results: IDs, queries, expected searches, ranges, article counts, and source membership passed. Summary accuracy, relevance, and comparison quality require review.\n", len(queries))
	return nil
}

func verifyLiveResults(input io.Reader, queries []string, expected map[string]searchParameters) error {
	requests := make(map[string]string)
	for i, query := range queries {
		want, exists := expected[query]
		if !exists || want.Topic == "" || want.Days < 1 || want.Days > 30 || want.Articles < 1 || want.Articles > 100 {
			return fmt.Errorf("request %d has no valid positive acceptance case", i+1)
		}
		requests[fmt.Sprintf("request_%03d", i+1)] = query
	}
	seen := make(map[string]bool)
	scanner := bufio.NewScanner(input)
	scanner.Buffer(make([]byte, 4096), 1048576)
	line := 0
	for scanner.Scan() {
		line++
		data := scanner.Bytes()
		if line == 1 {
			data = bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf})
		}
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(data, &fields); err != nil {
			return fmt.Errorf("result line %d is not valid JSON: %w", line, err)
		}
		for _, field := range []string{"id", "query", "search", "articles", "from_api", "sources"} {
			if _, exists := fields[field]; !exists {
				return fmt.Errorf("result line %d is missing %s", line, field)
			}
		}
		provenance := string(bytes.TrimSpace(fields["from_api"]))
		if provenance != "true" && provenance != "false" {
			return fmt.Errorf("result line %d requires boolean from_api provenance", line)
		}
		var result naturalResult
		decoder := json.NewDecoder(bytes.NewReader(data))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&result); err != nil {
			return fmt.Errorf("result line %d: %w", line, err)
		}
		var extra any
		if err := decoder.Decode(&extra); err != io.EOF {
			return fmt.Errorf("result line %d must contain one JSON object", line)
		}
		query, exists := requests[result.ID]
		if !exists || seen[result.ID] || result.Query != query {
			return fmt.Errorf("line %d has an unknown or duplicate request ID, or mismatched query", line)
		}
		seen[result.ID] = true
		if result.Error != "" || result.Search.Clarification != "" {
			return fmt.Errorf("%s reported a failure or clarification", result.ID)
		}
		want := expected[query]
		topic := strings.ToLower(strings.Join(strings.Fields(result.Search.Topic), " "))
		if topic != strings.ToLower(want.Topic) || result.Search.Days != want.Days || result.Search.Articles != want.Articles {
			return fmt.Errorf("%s extracted search differs from its acceptance case", result.ID)
		}
		if len(result.Articles) > result.Search.Articles {
			return fmt.Errorf("%s returned more articles than requested", result.ID)
		}
		allowed := make(map[string]bool)
		for _, article := range result.Articles {
			u, err := url.Parse(article.URL)
			if err != nil || u.Host == "" || u.User != nil || (u.Scheme != "https" && u.Scheme != "http") {
				return fmt.Errorf("%s has an invalid article URL", result.ID)
			}
			allowed[article.URL] = true
		}
		if len(result.Articles) == 0 {
			if result.Summary != "" || len(result.Sources) != 0 {
				return fmt.Errorf("%s summarized an empty result", result.ID)
			}
			continue
		}
		if strings.TrimSpace(result.Summary) == "" || len(result.Sources) == 0 || strings.Contains(result.Summary, "://") || strings.Contains(result.Summary, "www.") {
			return fmt.Errorf("%s requires a summary and separate source URLs", result.ID)
		}
		cited := make(map[string]bool)
		for _, source := range result.Sources {
			if !allowed[source] || cited[source] {
				return fmt.Errorf("%s has an unknown or duplicate source URL", result.ID)
			}
			cited[source] = true
		}
	}
	if err := scanner.Err(); err != nil {
		return fmt.Errorf("read results: %w", err)
	}
	if len(seen) != len(requests) {
		return fmt.Errorf("received %d results, expected %d", len(seen), len(requests))
	}
	return nil
}
