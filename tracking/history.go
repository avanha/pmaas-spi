package tracking

import (
	"context"
	"errors"
	"time"
)

// ErrNoData is returned by a history repo when it holds nothing for the entity (or nothing in the asked-for range
// that the call needs, such as a sample as of a time before the first row).
var ErrNoData = errors.New("no history data")

// ErrTooManyRows is returned by Samples when the range holds more rows than the limit. It is an error rather than a
// cut-short result because the rows dropped would be the newest, which a restore needs most.
var ErrTooManyRows = errors.New("too many history rows")

// Aggregate is how the values of a field are combined when a query groups rows into buckets.
type Aggregate int

const (
	AggregateAvg Aggregate = iota + 1
	AggregateMin
	AggregateMax
	// AggregateLast is the value of the latest row in the bucket.
	AggregateLast
	AggregateSum
	AggregateCount
)

// Bucket groups the rows of a query by time. The zero value means no grouping.
type Bucket struct {
	// Width is the width of a fixed-width bucket. Buckets are aligned to the Unix epoch, so they do not shift as
	// time moves. Zero when CalendarDay is set, or when the query is not bucketed.
	Width time.Duration
	// CalendarDay groups rows by calendar day in TimeZone. A day with a clock change is 23 or 25 hours long.
	CalendarDay bool
	// TimeZone is the IANA name of the zone for CalendarDay, for example "America/New_York". Required with
	// CalendarDay; "Local" is not a name a database can use.
	TimeZone string
}

// IsZero reports whether the bucket asks for no grouping.
func (b Bucket) IsZero() bool {
	return b.Width == 0 && !b.CalendarDay
}

// SeriesField names a field to read, and how to combine its values within a bucket.
type SeriesField struct {
	// Field is a field of the tracked struct: its Go name, or the name= override from its track tag.
	Field string
	// Aggregate is required when the query has a Bucket, and ignored otherwise. A field that is only stored when it
	// changes supports only AggregateLast, since averaging the values that happened to be stored would mislead.
	Aggregate Aggregate
}

// RangeQuery asks for fields over a time range, optionally grouped into buckets.
type RangeQuery struct {
	From time.Time
	// To is the end of the range; the zero value means now.
	To     time.Time
	Fields []SeriesField
	Bucket Bucket
	// Limit caps the number of rows returned; zero means the repo's own cap. Series.Truncated reports a cap that was hit.
	Limit int
}

// SeriesColumn holds the values of one field, one per entry of Series.Times. A value is a float64, int64, string or
// time.Time, or nil when there is none (an empty bucket, or an unknown value).
type SeriesColumn struct {
	Name   string
	Values []any
}

// Series is the answer to a RangeQuery: columns of values, aligned on the time of each row or the start of each bucket.
type Series struct {
	Times   []time.Time
	Columns []SeriesColumn
	// Truncated is true when the repo's row cap, or the query's Limit, cut the result short.
	Truncated bool
}

// TransitionsQuery asks when a field changed value.
type TransitionsQuery struct {
	From time.Time
	// To is the end of the range; the zero value means now.
	To    time.Time
	Field string
	Limit int
}

// Transition is the time a field took on a new value.
type Transition struct {
	Time  time.Time
	Value any
}

// Transitions is the answer to a TransitionsQuery.
type Transitions struct {
	// Start is the value of the field when the range began; nil when it was not known.
	Start any
	// Items are the changes within the range, oldest first. A value equal to Start is not a change.
	Items     []Transition
	Truncated bool
}

// Run is one run of the server, from the record the history provider keeps of starts and stops.
type Run struct {
	// Start is when the run began, as the history provider saw it: a little after the process started.
	Start time.Time
	// Stop is when the run ended with a clean stop. It is zero if no clean stop was recorded, which is the case both for
	// the run that is still going and for one that ended by a crash or a power cut. Such a run ended no later than the
	// start of the next one.
	Stop time.Time
}

// TrackableHistoryRepo is what an entity is given to read its own history. The data comes from whatever stores the
// entity's tracked samples. All methods are safe to call from any goroutine, and may block on I/O, so a plugin must not
// call them on its own goroutine.
type TrackableHistoryRepo interface {
	// GetMostRecentSample returns the entity's state as of now, as the entity's own tracked struct. It is
	// SampleAsOf with the current time, and is counted as a restore (see WithRestore).
	GetMostRecentSample() ResultOrError[DataSample]

	// SampleAsOf returns the entity's state as of the given time, as the entity's own tracked struct: for each
	// field the latest value at or before that time, so a field that is only stored when it changes still has a value.
	// The result is ErrNoData when nothing was stored at or before the time.
	SampleAsOf(ctx context.Context, at time.Time) ResultOrError[DataSample]

	// Samples returns the stored samples from From to To (zero To means now), oldest first, as the entity's own
	// tracked struct. A field that is only stored when it changes is filled forward, so every sample is complete.
	// A row with the same time as the one before it, a poll that saw nothing new, is dropped. limit zero means the
	// repo's own cap; more rows than that is ErrTooManyRows.
	Samples(ctx context.Context, from time.Time, to time.Time, limit int) ResultOrError[[]DataSample]

	// Range returns fields over a time range, optionally grouped into buckets.
	Range(ctx context.Context, query RangeQuery) ResultOrError[Series]

	// Transitions returns the times a field changed value within a range.
	Transitions(ctx context.Context, query TransitionsQuery) ResultOrError[Transitions]

	// Runs returns the runs of the server that overlap the range (zero To means now), oldest first. It is how a
	// reader of history can tell that the server restarted, for example to mark restarts on a graph. It says nothing
	// of the entity: every entity sees the same runs.
	Runs(ctx context.Context, from time.Time, to time.Time) ResultOrError[[]Run]
}
