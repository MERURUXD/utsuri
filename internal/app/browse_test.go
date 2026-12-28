package app

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"utsuri/internal/bangumi"
	"utsuri/internal/domain"
)

type browseTransport func(offset int) (total int, ids []int)

func (f browseTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	offset, err := strconv.Atoi(r.URL.Query().Get("offset"))
	if err != nil {
		return nil, err
	}
	total, ids := f(offset)
	status := 200
	if ids == nil && total < 0 {
		status = 400
	}
	var items []string
	for _, id := range ids {
		items = append(items, fmt.Sprintf(`{"id":%d,"name":"n%d"}`, id, id))
	}
	body := fmt.Sprintf(`{"total":%d,"data":[%s]}`, total, strings.Join(items, ","))
	return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}, nil
}

func idsOf(list domain.SubjectList) []int {
	var out []int
	for _, v := range list.Items {
		out = append(out, v.ID)
	}
	return out
}

func TestBrowseKeepsSeasons(t *testing.T) {
	now := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	answer := func(offset int) (int, []int) {
		return 5, [][]int{0: {1, 2}, 2: {2, 3}, 4: {4}}[offset]
	}
	calls, dir := 0, t.TempDir()
	a := New(Deps{Clock: func() time.Time { return now }, BrowseDir: dir, Bangumi: &bangumi.Client{HTTP: &http.Client{Transport: browseTransport(func(offset int) (int, []int) {
		calls++
		return answer(offset)
	})}}})
	q := domain.SubjectQuery{From: "2026-07-01", Until: "2026-10-01"}
	if _, ok := a.Browsed(q); ok || calls != 0 {
		t.Fatal("something before anything was asked")
	}
	list, err := a.Browse(t.Context(), q, 1)
	if err != nil || !slices.Equal(idsOf(list), []int{1, 2}) || list.Next != 2 || !list.FetchedAt.Equal(now) {
		t.Fatal(list, err)
	}
	now = now.Add(time.Hour)
	for range 2 {
		if list, err = a.BrowseMore(t.Context(), q, list); err != nil {
			t.Fatal(err)
		}
	}
	if !slices.Equal(idsOf(list), []int{1, 2, 3, 4}) || list.Next != 0 {
		t.Fatalf("pages give %+v", list)
	}
	if calls != 3 {
		t.Errorf("%d requests for 3 pages", calls)
	}
	kept, ok := a.Browsed(q)
	if !ok || !slices.Equal(idsOf(kept), idsOf(list)) || !kept.FetchedAt.Equal(now.Add(-time.Hour)) || calls != 3 {
		t.Errorf("kept %+v", kept)
	}
	if list, err = a.BrowseMore(t.Context(), q, list); err != nil || calls != 3 || len(list.Items) != 4 {
		t.Error("asks past the end")
	}
	// A failure leaves what there is.
	answer = func(int) (int, []int) { return -1, nil }
	if _, err = a.Browse(t.Context(), q, 1); err == nil {
		t.Fatal("no error")
	}
	if kept, ok = a.Browsed(q); !ok || len(kept.Items) != 4 {
		t.Error("a failure lost the season")
	}
	// Words are not written down.
	answer = func(int) (int, []int) { return 1, []int{1} }
	if _, err = a.Browse(t.Context(), domain.SubjectQuery{Text: "雪"}, 1); err != nil {
		t.Fatal(err)
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) != 1 {
		t.Errorf("%d files, %v", len(files), err)
	}
}

// One more or less at the front moves the rest by a place: page two alone
// would leave one out.
func TestBrowseMoreNoticesAChange(t *testing.T) {
	pages := func(int) (int, []int) { return 4, []int{1, 2} }
	a := New(Deps{Bangumi: &bangumi.Client{HTTP: &http.Client{Transport: browseTransport(func(offset int) (int, []int) { return pages(offset) })}}})
	list, err := a.Browse(t.Context(), domain.SubjectQuery{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	pages = func(offset int) (int, []int) { return 3, [][]int{0: {2, 3}, 2: {4}}[offset] }
	if list, err = a.BrowseMore(t.Context(), domain.SubjectQuery{}, list); err != nil || !slices.Equal(idsOf(list), []int{2, 3, 4}) {
		t.Errorf("got %v, %v", idsOf(list), err)
	}
}

func TestBrowseDue(t *testing.T) {
	now := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	a := New(Deps{Clock: func() time.Time { return now }})
	for _, tc := range []struct {
		until string
		age   time.Duration
		due   bool
	}{
		{"2027-01-01", 11 * time.Hour, false}, {"2027-01-01", 13 * time.Hour, true}, {"2026-10-01", 13 * time.Hour, true},
		{"2020-01-01", 13 * time.Hour, false}, {"2020-01-01", 8 * 24 * time.Hour, true}, {"", 13 * time.Hour, true},
	} {
		if got := a.BrowseDue(domain.SubjectQuery{Until: tc.until}, domain.SubjectList{FetchedAt: now.Add(-tc.age)}); got != tc.due {
			t.Errorf("%+v is due: %v", tc, got)
		}
	}
}
