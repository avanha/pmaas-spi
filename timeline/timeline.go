// Package timeline turns the history of a tracked field into stretches of time in which it had one state, for a data source that
// feeds a state strip: when a thermostat was heating, when a host was reachable. A stretch in which nothing can be said is a stretch
// of NoData, and is never taken for a state.
package timeline

import (
	"context"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/avanha/pmaas-spi"
	"github.com/avanha/pmaas-spi/tracking"
)

// NoData is the state of a stretch in which it is not known what the state was.
const NoData = -1

const (
	// DefaultMaxChanges is how many changes of the field a range may have, if the config does not say.
	DefaultMaxChanges = 5000
	// DefaultMaxRows is how many rows a range may have for working out when the field was known, if the config does not say.
	DefaultMaxRows = 20000
)

// Span is a stretch of time, from Start up to End.
type Span struct {
	Start time.Time
	End   time.Time
}

// Segment is a stretch of time in which the field was in one state, or it is not known what it was (NoData).
type Segment struct {
	Start time.Time
	End   time.Time
	State int
}

// Config says what a timeline is of.
type Config struct {
	// Field is the tracked field whose changes the segments follow.
	Field string
	// StateOf is the state of a value of the field, as the history gives it. It reports false for a value that is not one it knows:
	// at the start of the range that is NoData, and in a change it is skipped.
	StateOf func(value any) (state int, ok bool)
	// RowField is a field that is stored on every row, or any field of the entity, for finding when there are rows.
	RowField string
	// Hold is how long a row's value is taken to hold. Time with no row for longer than that is NoData: the entity was not
	// heard from, as when the server was not running. For an entity that is polled it is a little over the poll interval, and for
	// one that is pushed (stored when it changes) it is the longest it is quiet while it is connected.
	Hold time.Duration
	// Exclude, if set, gives stretches that are NoData whatever the rows say, such as the time a device said it was offline.
	Exclude func(ctx context.Context, repo tracking.TrackableHistoryRepo, from time.Time, end time.Time) ([]Span, error)
	// MaxChanges and MaxRows are the most changes and rows a range may have, and are the defaults if zero.
	MaxChanges int
	MaxRows    int
}

// Build is what the field was doing from the start of the range to its end, or to now if that is sooner. The segments follow each
// other from the start to the end, and neighbors are never of the same state. A range with more changes or rows than the config
// allows is an spi.ErrDataBadRequest. No history is no segments.
func Build(ctx context.Context, repo tracking.TrackableHistoryRepo, from time.Time, to time.Time, now time.Time, config Config) ([]Segment, error) {
	if repo == nil {
		return nil, nil
	}

	end := to

	if end.IsZero() || end.After(now) {
		end = now
	}

	if !end.After(from) {
		return nil, nil
	}

	maxChanges := orDefault(config.MaxChanges, DefaultMaxChanges)
	changes := repo.Transitions(ctx, tracking.TransitionsQuery{From: from, To: end, Field: config.Field, Limit: maxChanges})

	if err := QueryError(changes.Error); err != nil {
		return nil, err
	}

	if errors.Is(changes.Error, tracking.ErrNoData) {
		return nil, nil
	}

	if changes.Result.Truncated {
		return nil, fmt.Errorf("%w: the range has too many changes of %s", spi.ErrDataBadRequest, config.Field)
	}

	observed, err := observedSpans(ctx, repo, from, end, config)

	if err != nil {
		return nil, err
	}

	return clipToObserved(segments(changes.Result, from, end, config.StateOf), observed), nil
}

// QueryError is the error of a history query as the answer of a data source: a range that has too many rows is a bad request, and
// no data is not an error.
func QueryError(err error) error {
	switch {
	case err == nil, errors.Is(err, tracking.ErrNoData):
		return nil
	case errors.Is(err, tracking.ErrTooManyRows):
		return fmt.Errorf("%w: %v", spi.ErrDataBadRequest, err)
	default:
		return err
	}
}

// Response is the answer of a data source for segments: a row for each, at its start, with its state (no value for NoData) and its
// end. It is empty for no segments, and an error is passed on.
func Response(segments []Segment, err error) (spi.DataResponse, error) {
	if err != nil || len(segments) == 0 {
		return spi.DataResponse{}, err
	}

	response := spi.DataResponse{Times: make([]float64, len(segments))}
	states := make([]float64, len(segments))
	ends := make([]float64, len(segments))

	for i, s := range segments {
		response.Times[i] = epochSeconds(s.Start)
		ends[i] = epochSeconds(s.End)
		states[i] = float64(s.State)

		if s.State == NoData {
			states[i] = math.NaN()
		}
	}

	response.Columns = []spi.DataColumn{
		{Name: "state", Values: spi.Values(states)},
		{Name: "end", Unit: "s", Values: spi.Values(ends)},
	}

	return response, nil
}

// Subtract is the spans, less the time that is in any of the others. Both are in order and do not overlap.
func Subtract(spans []Span, others []Span) []Span {
	var result []Span

	for _, s := range spans {
		start := s.Start

		for _, other := range others {
			if !other.End.After(start) || !other.Start.Before(s.End) {
				continue
			}

			if other.Start.After(start) {
				result = append(result, Span{start, other.Start})
			}

			start = maxTime(start, other.End)
		}

		if s.End.After(start) {
			result = append(result, Span{start, s.End})
		}
	}

	return result
}

func epochSeconds(t time.Time) float64 {
	return float64(t.UnixNano()) / 1e9
}

func orDefault(value int, fallback int) int {
	if value > 0 {
		return value
	}

	return fallback
}

// segments are the stretches of the range in each state, from the value at its start and the changes in it. Before the first value
// that is known, it is not known.
func segments(transitions tracking.Transitions, from time.Time, end time.Time, stateOf func(any) (int, bool)) []Segment {
	var result []Segment

	state, at := NoData, from

	if known, ok := stateOf(transitions.Start); ok {
		state = known
	}

	for _, item := range transitions.Items {
		next, ok := stateOf(item.Value)

		if !ok || item.Time.Before(from) || !item.Time.Before(end) {
			continue
		}

		result = appendSegment(result, Segment{Start: at, End: item.Time, State: state})
		state, at = next, item.Time
	}

	return appendSegment(result, Segment{Start: at, End: end, State: state})
}

// appendSegment adds a segment, joining it to the one before if they are of the same state, and leaving it out if it has no length.
func appendSegment(segments []Segment, next Segment) []Segment {
	if !next.End.After(next.Start) {
		return segments
	}

	if last := len(segments) - 1; last >= 0 && segments[last].State == next.State && segments[last].End.Equal(next.Start) {
		segments[last].End = next.End

		return segments
	}

	return append(segments, next)
}

// observedSpans are the stretches of the range in which the field is known: from each row of the history, for as long as a value is
// taken to hold, less what the config excludes. The newest row before the range still holds into it.
func observedSpans(ctx context.Context, repo tracking.TrackableHistoryRepo, from time.Time, end time.Time, config Config) ([]Span, error) {
	times, err := rowTimes(ctx, repo, from, end, config)

	if err != nil {
		return nil, err
	}

	if prior := repo.SampleAsOf(ctx, from); prior.Error == nil && !prior.Result.LastUpdateTime.After(from) {
		times = append([]time.Time{prior.Result.LastUpdateTime}, times...)
	}

	var observed []Span

	for _, rowTime := range times {
		held := Span{maxTime(rowTime, from), minTime(rowTime.Add(config.Hold), end)}

		if !held.End.After(held.Start) {
			continue
		}

		if last := len(observed) - 1; last >= 0 && !held.Start.After(observed[last].End) {
			observed[last].End = maxTime(observed[last].End, held.End)

			continue
		}

		observed = append(observed, held)
	}

	if config.Exclude == nil {
		return observed, nil
	}

	excluded, err := config.Exclude(ctx, repo, from, end)

	if err != nil {
		return nil, err
	}

	return Subtract(observed, excluded), nil
}

// clipToObserved cuts each segment to the observed spans: what is outside them is a stretch with no data. The result covers what the
// segments did, with neighbors of the same state joined.
func clipToObserved(segments []Segment, observed []Span) []Segment {
	var result []Segment

	for _, s := range segments {
		cursor := s.Start

		for _, o := range observed {
			start, end := maxTime(o.Start, s.Start), minTime(o.End, s.End)

			if !end.After(start) {
				continue
			}

			result = appendSegment(result, Segment{cursor, start, NoData})
			result = appendSegment(result, Segment{start, end, s.State})
			cursor = end
		}

		result = appendSegment(result, Segment{cursor, s.End, NoData})
	}

	return result
}

func maxTime(a time.Time, b time.Time) time.Time {
	if a.After(b) {
		return a
	}

	return b
}

func minTime(a time.Time, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}

	return b
}

// rowTimes are the times of the rows of the range, oldest first. A range with more rows than the config allows is not read row by
// row: it is read as buckets, with the time of the first and of the last row of each, so what is lost is only a gap inside a bucket.
// The buckets are as narrow as the rows can be held (a gap inside one is shorter than a row holds, so it is not a gap) and wide
// enough for the range to fit in half the rows, which makes the gap that can be missed a small part of the range, less than a point
// of a chart.
func rowTimes(ctx context.Context, repo tracking.TrackableHistoryRepo, from time.Time, end time.Time, config Config) ([]time.Time, error) {
	maxRows := orDefault(config.MaxRows, DefaultMaxRows)
	rows := repo.Range(ctx, tracking.RangeQuery{
		From: from, To: end, Fields: []tracking.SeriesField{{Field: config.RowField, Aggregate: tracking.AggregateLast}}, Limit: maxRows})

	if err := QueryError(rows.Error); err != nil {
		return nil, err
	}

	if !rows.Result.Truncated {
		return rows.Result.Times, nil
	}

	width := bucketWidth(end.Sub(from), maxRows, config.Hold)
	buckets := repo.Range(ctx, tracking.RangeQuery{
		From: from, To: end, Bucket: tracking.Bucket{Width: width}, Limit: maxRows, Fields: []tracking.SeriesField{
			{Field: "LastUpdateTime", Aggregate: tracking.AggregateMin}, {Field: "LastUpdateTime", Aggregate: tracking.AggregateMax}}})

	if err := QueryError(buckets.Error); err != nil {
		return nil, err
	}

	if buckets.Result.Truncated || len(buckets.Result.Columns) < 2 {
		return nil, fmt.Errorf("%w: the range has too many rows", spi.ErrDataBadRequest)
	}

	var times []time.Time

	for i := range buckets.Result.Times {
		for _, column := range buckets.Result.Columns[:2] {
			if i < len(column.Values) {
				if t, ok := column.Values[i].(time.Time); ok && (len(times) == 0 || t.After(times[len(times)-1])) {
					times = append(times, t)
				}
			}
		}
	}

	return times, nil
}

// bucketWidth is the width of the buckets that read a range: the time a row is held, or more if the range would need more than half
// the rows allowed, rounded up to the second.
func bucketWidth(span time.Duration, maxRows int, hold time.Duration) time.Duration {
	width := span / time.Duration(maxRows/2)

	if width < hold {
		width = hold
	}

	return (width + time.Second - 1).Truncate(time.Second)
}
