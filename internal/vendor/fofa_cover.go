package vendor

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// fofaSurveyPause is the gap between FOFA survey calls.
var fofaSurveyPause = 3200 * time.Millisecond

const fofaSurveyFields = "host,ip,domain,title,lastupdatetime"

// searchFOFACovered reads a FOFA query one window at a time.
// Each call keeps one page of at most fofaSurveyPageSize rows. That page is one
// time window, as wide as the rows it contains. A full page continues with
// before set to the oldest lastupdatetime in the page, until the rows read
// cover the first call's size, a page comes back short, the cursor does not
// move earlier, or the query budget is spent.
// The walk stops after fofaSurveyQueries calls, or sooner when the account
// reports a smaller non-negative remain_api_query. A later before query can
// report a larger size; that size does not extend the walk.
func searchFOFACovered(ctx context.Context, client *http.Client, base string, creds Creds, query string) ([]Hit, int, error) {
	budget := fofaSurveyQueries
	if remain, ok := fofaRemainQueries(ctx, client, base, creds); ok && remain >= 0 && remain < budget {
		budget = remain
	}
	if budget == 0 {
		return nil, 0, fmt.Errorf("FOFA: 查询次数已用完")
	}
	query = strings.TrimSpace(query)
	var all []Hit
	var matched, seen int
	var note error
	before := ""
	var cursor time.Time
	for searched := 0; ; searched++ {
		if err := ctx.Err(); err != nil {
			if len(all) == 0 && matched == 0 {
				return nil, 0, err
			}
			return dedupeHits(all), matchedOrSeen(matched, seen), err
		}
		if budget <= 0 {
			note = fmt.Errorf("FOFA: 查询次数已用完")
			break
		}
		if searched > 0 {
			if err := waitSurvey(ctx, fofaSurveyPause); err != nil {
				if len(all) == 0 && matched == 0 {
					return nil, 0, err
				}
				return dedupeHits(all), matchedOrSeen(matched, seen), err
			}
		}
		q := query
		if before != "" {
			q = query + ` && before="` + before + `"`
		}
		want := fofaSurveyPageSize
		if matched > seen && matched-seen < want {
			want = matched - seen
		}
		hits, raw, total, oldest, err := searchFOFAWindow(ctx, client, base, creds, q, want)
		budget--
		if err != nil {
			if strings.Contains(err.Error(), "已用完") || (len(all) == 0 && matched == 0) {
				return dedupeHits(all), matchedOrSeen(matched, seen), err
			}
			note = err
			break
		}
		if before == "" && total > matched {
			matched = total
		}
		all = append(all, hits...)
		seen += raw
		if (matched > 0 && seen >= matched) || raw < want {
			break
		}
		next, at, ok := fofaBeforeCursor(oldest)
		if !ok || (before != "" && !at.Before(cursor)) {
			break
		}
		cursor = at
		before = next
	}
	return dedupeHits(all), matchedOrSeen(matched, seen), note
}

// fofaBeforeCursor returns the before value for the next window.
// The value is the oldest lastupdatetime already read, so the next window is
// everything older than that page. The page itself may span many hours.
func fofaBeforeCursor(oldest string) (string, time.Time, bool) {
	parsed, ok := parseFOFATime(oldest)
	if !ok {
		return "", time.Time{}, false
	}
	return parsed.Format("2006-01-02 15:04:05"), parsed, true
}

func parseFOFATime(raw string) (time.Time, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}, false
	}
	parsed, err := time.ParseInLocation("2006-01-02 15:04:05", raw, time.UTC)
	if err != nil {
		parsed, err = time.ParseInLocation("2006-01-02", raw, time.UTC)
		if err != nil {
			return time.Time{}, false
		}
	}
	return parsed, true
}

func searchFOFAWindow(ctx context.Context, client *http.Client, base string, creds Creds, query string, size int) ([]Hit, int, int, string, error) {
	client = withFOFAWindowTimeout(client)
	var last error
	for attempt := 0; attempt < 5; attempt++ {
		if attempt > 0 {
			if err := waitSurvey(ctx, time.Duration(1<<(attempt-1))*time.Second); err != nil {
				return nil, 0, 0, "", err
			}
		}
		hits, raw, total, oldest, err := fetchFOFASurvey(ctx, client, base, creds, query, 1, size)
		if err == nil || !retryableVendor(err) {
			return hits, raw, total, oldest, err
		}
		last = err
	}
	return nil, 0, 0, "", last
}

// withFOFAWindowTimeout gives a full page of survey rows two minutes to arrive.
func withFOFAWindowTimeout(client *http.Client) *http.Client {
	if client == nil {
		return &http.Client{Timeout: 2 * time.Minute}
	}
	if client.Timeout <= 0 || client.Timeout >= 2*time.Minute {
		return client
	}
	next := *client
	next.Timeout = 2 * time.Minute
	return &next
}
