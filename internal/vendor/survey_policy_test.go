package vendor

import (
	"errors"
	"testing"
)

func TestSurveyPageWalkAndRetries(t *testing.T) {
	if surveyDone(fofaSurveyPageSize, fofaSurveyPageSize, fofaSurveyPageSize*6, fofaSurveyPageSize) {
		t.Fatal("a full page continues while the reported total is still ahead")
	}
	if surveyDone(SurveyPageSize, fofaSurveyPageSize, fofaSurveyPageSize+500, SurveyPageSize) {
		t.Fatal("a full Shodan page continues while the reported total is still ahead")
	}
	if !surveyDone(5000, 15000, 15000, fofaSurveyPageSize) {
		t.Fatal("a query stops once the rows cover the reported total")
	}
	if !retryableVendor(errors.New("FOFA: 429 Too Many Requests: slow down")) {
		t.Fatal("429 should be retried")
	}
	if !retryableVendor(errors.New("FOFA: 502 Bad Gateway: upstream")) || !retryableVendor(errors.New("FOFA: 504 Gateway Timeout: upstream")) {
		t.Fatal("gateway errors should be retried")
	}
	if !retryableVendor(errors.New("FOFA: 500 Internal Server Error")) || !retryableVendor(errors.New("read tcp: connection reset by peer")) {
		t.Fatal("a server error or a reset connection should be retried")
	}
	if retryableVendor(errors.New("FOFA: 查询额度已用完")) {
		t.Fatal("exhausted quota should stop")
	}
	if !retryableVendor(errors.New(`Get "https://api.example/search?key=***": context deadline exceeded (Client.Timeout exceeded while awaiting headers)`)) {
		t.Fatal("a slow page should be retried")
	}
	if retryableVendor(errors.New("context canceled")) {
		t.Fatal("a cancelled request should stop")
	}
}
