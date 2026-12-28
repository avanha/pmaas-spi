package timeline

import (
	"context"
	"errors"
	"math"
	"testing"
	"time"

	"github.com/avanha/pmaas-spi"
	"github.com/avanha/pmaas-spi/tracking"
)

var day = time.Date(2026, 12, 27, 0, 0, 0, 0, time.UTC)

func at(minutes int) time.Time { return day.Add(time.Duration(minutes) * time.Minute) }

// fakeRepo is a history repo with the answers to the questions a timeline asks: the changes of the field, and the times of the rows.
type fakeRepo struct {
	tracking.TrackableHistoryRepo

	changes tracking.ResultOrError[tracking.Transitions]
	rows    []time.Time
	// tooManyRows says the rows are more than were asked for, and tooManyBuckets that so are the buckets.
	tooManyRows    bool
	tooManyBuckets bool
	rowQuery       tracking.RangeQuery
	bucketQuery    tracking.RangeQuery
}

func (r *fakeRepo) Transitions(context.Context, tracking.TransitionsQuery) tracking.ResultOrError[tracking.Transitions] {
	return r.changes
}

func (r *fakeRepo) Range(_ context.Context, query tracking.RangeQuery) tracking.ResultOrError[tracking.Series] {
	if !query.Bucket.IsZero() {
		r.bucketQuery = query

		return tracking.ResultOrError[tracking.Series]{Result: r.buckets(query)}
	}

	r.rowQuery = query

	var series tracking.Series

	for _, row := range r.rows {
		if !row.Before(query.From) && !row.After(query.To) {
			series.Times = append(series.Times, row)
		}
	}

	series.Truncated = r.tooManyRows

	return tracking.ResultOrError[tracking.Series]{Result: series}
}

// buckets answers a bucketed query for the first and the last time of the rows of each bucket.
func (r *fakeRepo) buckets(query tracking.RangeQuery) tracking.Series {
	series := tracking.Series{Columns: make([]tracking.SeriesColumn, 2), Truncated: r.tooManyBuckets}
	var start time.Time

	for _, row := range r.rows {
		if row.Before(query.From) || row.After(query.To) {
			continue
		}

		bucketStart := row.Truncate(query.Bucket.Width)

		if n := len(series.Times); n == 0 || !bucketStart.Equal(start) {
			start = bucketStart
			series.Times = append(series.Times, start)
			series.Columns[0].Values = append(series.Columns[0].Values, row)
			series.Columns[1].Values = append(series.Columns[1].Values, row)

			continue
		}

		series.Columns[1].Values[len(series.Times)-1] = row
	}

	return series
}

func (r *fakeRepo) SampleAsOf(_ context.Context, when time.Time) tracking.ResultOrError[tracking.DataSample] {
	var newest time.Time

	for _, row := range r.rows {
		if !row.After(when) && row.After(newest) {
			newest = row
		}
	}

	if newest.IsZero() {
		return tracking.ResultOrError[tracking.DataSample]{Error: tracking.ErrNoData}
	}

	return tracking.ResultOrError[tracking.DataSample]{Result: tracking.DataSample{LastUpdateTime: newest}}
}

func every(fromMinutes int, toMinutes int, stepMinutes int) []time.Time {
	var rows []time.Time

	for m := fromMinutes; m <= toMinutes; m += stepMinutes {
		rows = append(rows, at(m))
	}

	return rows
}

func changes(start any, items ...tracking.Transition) tracking.ResultOrError[tracking.Transitions] {
	return tracking.ResultOrError[tracking.Transitions]{Result: tracking.Transitions{Start: start, Items: items}}
}

func change(minutes int, value any) tracking.Transition {
	return tracking.Transition{Time: at(minutes), Value: value}
}

const (
	down = 0
	up   = 1
)

// reachability is the config of a field of 0 and 1, and a row is taken to hold for ten minutes.
func reachability() Config {
	return Config{
		Field: "Reachability", RowField: "PingPacketLoss", Hold: 10 * time.Minute,
		StateOf: func(value any) (int, bool) {
			switch value {
			case int64(0):
				return down, true
			case int64(1):
				return up, true
			}

			return 0, false
		},
	}
}

func seg(from int, to int, state int) Segment { return Segment{at(from), at(to), state} }

func equal(a []Segment, b []Segment) bool {
	if len(a) != len(b) {
		return false
	}

	for i := range a {
		if !a[i].Start.Equal(b[i].Start) || !a[i].End.Equal(b[i].End) || a[i].State != b[i].State {
			return false
		}
	}

	return true
}

func build(t *testing.T, repo *fakeRepo, config Config, from int, to int) []Segment {
	t.Helper()

	result, err := Build(context.Background(), repo, at(from), at(to), at(10000), config)

	if err != nil {
		t.Fatal(err)
	}

	return result
}

func TestBuild_FollowsTheValueFromItsStartThroughItsChanges(t *testing.T) {
	repo := &fakeRepo{changes: changes(int64(1), change(60, int64(0)), change(90, int64(1))), rows: every(0, 200, 5)}

	want := []Segment{seg(0, 60, up), seg(60, 90, down), seg(90, 200, up)}

	if got := build(t, repo, reachability(), 0, 200); !equal(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}

	if q := repo.rowQuery; len(q.Fields) != 1 || q.Fields[0].Field != "PingPacketLoss" || q.Limit != DefaultMaxRows {
		t.Errorf("the rows are found by the row field: %+v", q)
	}
}

func TestBuild_BeforeTheFirstKnownValueIsNoDataAndAValueItDoesNotKnowIsSkipped(t *testing.T) {
	repo := &fakeRepo{changes: changes(nil, change(60, int64(1)), change(70, int64(7)), change(80, int64(0))), rows: every(0, 100, 5)}

	want := []Segment{seg(0, 60, NoData), seg(60, 80, up), seg(80, 100, down)}

	if got := build(t, repo, reachability(), 0, 100); !equal(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestBuild_ASilenceLongerThanARowHoldsIsNoData(t *testing.T) {
	// Rows every five minutes until minute 100, then none until minute 300.
	rows := append(every(0, 100, 5), every(300, 400, 5)...)
	repo := &fakeRepo{changes: changes(int64(1), change(120, int64(0))), rows: rows}

	got := build(t, repo, reachability(), 0, 410)

	// The value changed in the middle of the silence, and the silence is still no data.
	want := []Segment{seg(0, 110, up), seg(110, 300, NoData), seg(300, 410, down)}

	if !equal(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestBuild_ARowBeforeTheRangeStillHoldsIntoItAndNoRowAtAllIsNoData(t *testing.T) {
	repo := &fakeRepo{changes: changes(int64(1)), rows: []time.Time{at(-5)}}

	if got, want := build(t, repo, reachability(), 0, 100), []Segment{seg(0, 5, up), seg(5, 100, NoData)}; !equal(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}

	repo.rows = nil

	if got, want := build(t, repo, reachability(), 0, 100), []Segment{seg(0, 100, NoData)}; !equal(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestBuild_WhatTheConfigExcludesIsNoData(t *testing.T) {
	repo := &fakeRepo{changes: changes(int64(1)), rows: every(0, 100, 5)}
	config := reachability()
	config.Exclude = func(context.Context, tracking.TrackableHistoryRepo, time.Time, time.Time) ([]Span, error) {
		return []Span{{at(20), at(50)}}, nil
	}

	want := []Segment{seg(0, 20, up), seg(20, 50, NoData), seg(50, 110, up)}

	if got := build(t, repo, config, 0, 110); !equal(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}

	boom := errors.New("boom")
	config.Exclude = func(context.Context, tracking.TrackableHistoryRepo, time.Time, time.Time) ([]Span, error) {
		return nil, boom
	}

	if _, err := Build(context.Background(), repo, at(0), at(110), at(10000), config); !errors.Is(err, boom) {
		t.Errorf("the error of the exclusion: %v", err)
	}
}

func TestBuild_EndsAtNowForARangeThatEndsLaterAndAnEmptyRangeIsNothing(t *testing.T) {
	repo := &fakeRepo{changes: changes(int64(1)), rows: every(0, 400, 5)}

	got, err := Build(context.Background(), repo, at(0), at(1000), at(200), reachability())

	if err != nil || !equal(got, []Segment{seg(0, 200, up)}) {
		t.Errorf("%v %+v", err, got)
	}

	if got, err := Build(context.Background(), repo, at(300), at(100), at(1000), reachability()); err != nil || got != nil {
		t.Errorf("a range that ends before it starts: %v %+v", err, got)
	}
}

func TestBuild_NoHistoryIsNothingAndAFailureOrTooManyChangesOrRowsIsAnError(t *testing.T) {
	if got, err := Build(context.Background(), nil, at(0), at(100), at(1000), reachability()); err != nil || got != nil {
		t.Errorf("no repo: %v %+v", err, got)
	}

	repo := &fakeRepo{changes: tracking.ResultOrError[tracking.Transitions]{Error: tracking.ErrNoData}}

	if got, err := Build(context.Background(), repo, at(0), at(100), at(1000), reachability()); err != nil || got != nil {
		t.Errorf("no data: %v %+v", err, got)
	}

	boom := errors.New("boom")
	repo = &fakeRepo{changes: tracking.ResultOrError[tracking.Transitions]{Error: boom}}

	if _, err := Build(context.Background(), repo, at(0), at(100), at(1000), reachability()); !errors.Is(err, boom) {
		t.Errorf("a failure is passed on: %v", err)
	}

	repo = &fakeRepo{changes: tracking.ResultOrError[tracking.Transitions]{Result: tracking.Transitions{Truncated: true}}}

	if _, err := Build(context.Background(), repo, at(0), at(100), at(1000), reachability()); !errors.Is(err, spi.ErrDataBadRequest) {
		t.Errorf("too many changes: %v", err)
	}

	repo = &fakeRepo{changes: changes(int64(1)), rows: every(0, 100, 5), tooManyRows: true, tooManyBuckets: true}

	if _, err := Build(context.Background(), repo, at(0), at(100), at(1000), reachability()); !errors.Is(err, spi.ErrDataBadRequest) {
		t.Errorf("too many rows: %v", err)
	}
}

func TestQueryError_TooManyRowsIsABadRequestAndNoDataIsNotAnError(t *testing.T) {
	if QueryError(nil) != nil || QueryError(tracking.ErrNoData) != nil {
		t.Error("no error")
	}

	if err := QueryError(tracking.ErrTooManyRows); !errors.Is(err, spi.ErrDataBadRequest) {
		t.Errorf("%v", err)
	}

	boom := errors.New("boom")

	if QueryError(boom) != boom {
		t.Error("another error is as it is")
	}
}

func TestResponse_IsARowForEachSegmentWithItsEndAndNoValueForNoData(t *testing.T) {
	response, err := Response([]Segment{seg(0, 10, up), seg(10, 20, NoData)}, nil)

	if err != nil || len(response.Times) != 2 || len(response.Columns) != 2 {
		t.Fatalf("%v %+v", err, response)
	}

	state, end := response.Columns[0], response.Columns[1]

	if state.Name != "state" || state.Values[0] == nil || *state.Values[0] != up || state.Values[1] != nil {
		t.Errorf("states: %+v", state)
	}

	if end.Name != "end" || end.Unit != "s" || math.Abs(*end.Values[0]-float64(at(10).Unix())) > 0.001 || response.Times[1] != float64(at(10).Unix()) {
		t.Errorf("ends: %+v %v", end, response.Times)
	}

	if r, err := Response(nil, nil); err != nil || len(r.Times) != 0 {
		t.Errorf("no segments is empty: %v %+v", err, r)
	}

	boom := errors.New("boom")

	if _, err := Response([]Segment{seg(0, 10, up)}, boom); err != boom {
		t.Errorf("an error is passed on: %v", err)
	}
}

func TestSubtract_CutsSpansExactly(t *testing.T) {
	cut := Subtract([]Span{{at(0), at(100)}}, []Span{{at(10), at(20)}, {at(90), at(120)}})

	if len(cut) != 2 || cut[0] != (Span{at(0), at(10)}) || cut[1] != (Span{at(20), at(90)}) {
		t.Errorf("%+v", cut)
	}

	if got := Subtract([]Span{{at(0), at(10)}}, nil); len(got) != 1 {
		t.Errorf("nothing to cut: %+v", got)
	}

	if got := Subtract([]Span{{at(10), at(20)}}, []Span{{at(0), at(50)}}); len(got) != 0 {
		t.Errorf("all cut: %+v", got)
	}
}

func TestBuild_ARangeWithTooManyRowsIsReadAsBucketsAndAGapBiggerThanARowHoldsIsStillFound(t *testing.T) {
	// Rows every minute, held for 3, with nothing from minute 200 to 400. Reading each row is too many, so the first and last row of
	// each bucket is read, which is the same answer.
	rows := append(every(0, 200, 1), every(400, 600, 1)...)
	repo := &fakeRepo{changes: changes(int64(1)), rows: rows, tooManyRows: true}
	config := reachability()
	config.Hold = 3 * time.Minute

	segments, err := Build(context.Background(), repo, at(0), at(600), at(1000), config)

	if err != nil {
		t.Fatal(err)
	}

	want := []Segment{{at(0), at(203), 1}, {at(203), at(400), NoData}, {at(400), at(600), 1}}

	if len(segments) != len(want) {
		t.Fatalf("got %+v, want %+v", segments, want)
	}

	for i := range want {
		if segments[i] != want[i] {
			t.Errorf("segment %d: got %+v, want %+v", i, segments[i], want[i])
		}
	}

	if q := repo.bucketQuery; q.Bucket.Width != 3*time.Minute || len(q.Fields) != 2 ||
		q.Fields[0].Aggregate != tracking.AggregateMin || q.Fields[1].Aggregate != tracking.AggregateMax {
		t.Errorf("the first and last row time of each bucket, as narrow as a row holds: %+v", q)
	}
}

func TestBucketWidth_IsTheHoldUnlessTheRangeNeedsMoreThanHalfTheRows(t *testing.T) {
	// 7 days in at most 10,000 buckets is 1 minute, less than a row holds.
	if got := bucketWidth(7*24*time.Hour, 20000, 3*time.Minute); got != 3*time.Minute {
		t.Errorf("%v", got)
	}

	// 30 days is 4.32 minutes, and 90 days is 12.96.
	if got := bucketWidth(30*24*time.Hour, 20000, 3*time.Minute); got != 4*time.Minute+20*time.Second {
		t.Errorf("%v", got)
	}

	if got := bucketWidth(90*24*time.Hour, 20000, 3*time.Minute); got != 12*time.Minute+58*time.Second {
		t.Errorf("%v", got)
	}
}

func TestBuild_BucketsWiderThanARowHoldsDoNotLeaveAGapInsideThem(t *testing.T) {
	// Rows every minute, held for 3. With so few rows allowed the buckets are 12 minutes wide, so a bucket holds a dozen rows and the
	// first and the last of them are 11 minutes apart: the stretch between them has rows, and is not a gap. Only the silence from
	// minute 300 to 400 is.
	rows := append(every(0, 300, 1), every(400, 600, 1)...)
	repo := &fakeRepo{changes: changes(int64(1)), rows: rows, tooManyRows: true}
	config := reachability()
	config.Hold = 3 * time.Minute
	config.MaxRows = 100

	segments, err := Build(context.Background(), repo, at(0), at(600), at(1000), config)

	if err != nil {
		t.Fatal(err)
	}

	if repo.bucketQuery.Bucket.Width <= config.Hold {
		t.Fatalf("the test needs buckets wider than the hold: %v", repo.bucketQuery.Bucket.Width)
	}

	// The silence is found to within a bucket: it starts after the last row of the bucket that has minute 300, and ends at the first
	// row of the bucket that has minute 400.
	if len(segments) != 3 || segments[0].State != 1 || segments[1].State != NoData || segments[2].State != 1 {
		t.Fatalf("one gap and no more: %+v", segments)
	}

	if segments[1].Start.Before(at(300)) || segments[1].Start.After(at(300).Add(config.Hold+repo.bucketQuery.Bucket.Width)) ||
		segments[1].End.After(at(400)) || segments[1].End.Before(at(400).Add(-repo.bucketQuery.Bucket.Width)) {
		t.Errorf("the gap is where the silence is, to within a bucket: %+v", segments[1])
	}

	// Without a silence there is no gap at all.
	repo = &fakeRepo{changes: changes(int64(1)), rows: every(0, 600, 1), tooManyRows: true}

	segments, err = Build(context.Background(), repo, at(0), at(600), at(1000), config)

	if err != nil || len(segments) != 1 || segments[0].State != 1 || !segments[0].Start.Equal(at(0)) || !segments[0].End.Equal(at(600)) {
		t.Errorf("no gap: %v %+v", err, segments)
	}
}
