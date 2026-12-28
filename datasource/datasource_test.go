package datasource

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

// rangeRepo answers each range query with the next of its results, and keeps the queries.
type rangeRepo struct {
	tracking.TrackableHistoryRepo

	results []tracking.ResultOrError[tracking.Series]
	queries []tracking.RangeQuery
}

func (r *rangeRepo) Range(_ context.Context, query tracking.RangeQuery) tracking.ResultOrError[tracking.Series] {
	r.queries = append(r.queries, query)

	result := r.results[0]

	if len(r.results) > 1 {
		r.results = r.results[1:]
	}

	return result
}

func request(from time.Time, to time.Time, maxPoints int) spi.DataRequest {
	return spi.DataRequest{From: from, To: to, MaxPoints: maxPoints, Location: time.UTC}
}

func series(times int, columns ...[]any) tracking.Series {
	s := tracking.Series{}

	for i := 0; i < times; i++ {
		s.Times = append(s.Times, day.Add(time.Duration(i)*time.Minute))
	}

	for _, values := range columns {
		s.Columns = append(s.Columns, tracking.SeriesColumn{Values: values})
	}

	return s
}

func TestBucketFor_IsTheSmallestStepThatMakesNoMoreThanMaxPoints(t *testing.T) {
	for name, c := range map[string]struct {
		span      time.Duration
		maxPoints int
		want      tracking.Bucket
	}{
		"an hour in 100 points":   {time.Hour, 100, tracking.Bucket{Width: time.Minute}},
		"a day in 100 points":     {24 * time.Hour, 100, tracking.Bucket{Width: 15 * time.Minute}},
		"a week in 100 points":    {7 * 24 * time.Hour, 100, tracking.Bucket{Width: 6 * time.Hour}},
		"a year in 100 points":    {365 * 24 * time.Hour, 100, tracking.Bucket{CalendarDay: true, TimeZone: "UTC"}},
		"nothing finer than none": {time.Minute, 1000, tracking.Bucket{Width: time.Minute}},
	} {
		if got := BucketFor(request(day, day.Add(c.span), c.maxPoints)); got != c.want {
			t.Errorf("%s: got %+v, want %+v", name, got, c.want)
		}
	}

	// A zone a database cannot use makes the day 24 hours.
	local := request(day, day.Add(365*24*time.Hour), 100)
	local.Location = time.Local

	if got := BucketFor(local); got != (tracking.Bucket{Width: 24 * time.Hour}) {
		t.Errorf("local: %+v", got)
	}
}

func TestQuery_ReturnsTheRowsAsTheyAreStoredIfThereAreNoMoreThanCanBeUsed(t *testing.T) {
	repo := &rangeRepo{results: []tracking.ResultOrError[tracking.Series]{{Result: series(3, []any{1.0, 2.0, 3.0})}}}

	response, err := Query(context.Background(), repo, request(day, day.Add(time.Hour), 100), []Spec{{Field: "Temperature", Name: "temperature", Unit: "C"}})

	if err != nil || len(response.Times) != 3 || len(repo.queries) != 1 {
		t.Fatalf("%v %+v %d queries", err, response, len(repo.queries))
	}

	if q := repo.queries[0]; !q.Bucket.IsZero() || q.Limit != 100 {
		t.Errorf("raw, limited to what can be used: %+v", q)
	}
}

func TestQuery_FallsBackToBucketsWithTheAggregateOfEachColumn(t *testing.T) {
	// The raw query fills the limit, so it is asked again in buckets.
	repo := &rangeRepo{results: []tracking.ResultOrError[tracking.Series]{
		{Result: series(2, []any{1.0, 2.0})}, {Result: series(2, []any{1.0, 2.0}, []any{1.0, 2.0}, []any{"a", "b"})}}}
	specs := []Spec{{Field: "A"}, {Field: "B", Aggregate: tracking.AggregateMax}, {Field: "C", Last: true, Aggregate: tracking.AggregateMax}}

	if _, err := Query(context.Background(), repo, request(day, day.Add(time.Hour), 2), specs); err != nil {
		t.Fatal(err)
	}

	if len(repo.queries) != 2 {
		t.Fatalf("two queries: %+v", repo.queries)
	}

	fields := repo.queries[1].Fields

	if repo.queries[1].Bucket.IsZero() || fields[0].Aggregate != tracking.AggregateAvg || fields[1].Aggregate != tracking.AggregateMax ||
		fields[2].Aggregate != tracking.AggregateLast {
		t.Errorf("bucketed, the average by default, the aggregate of the spec, and the last for a field stored on change: %+v", repo.queries[1])
	}
}

func TestQuery_NoRepoOrNoDataIsEmptyAndTooManyRowsIsABadRequest(t *testing.T) {
	if response, err := Query(context.Background(), nil, request(day, day.Add(time.Hour), 10), nil); err != nil || len(response.Times) != 0 {
		t.Errorf("no repo: %v %+v", err, response)
	}

	repo := &rangeRepo{results: []tracking.ResultOrError[tracking.Series]{{Error: tracking.ErrNoData}}}

	if response, err := Query(context.Background(), repo, request(day, day.Add(time.Hour), 10), nil); err != nil || len(response.Times) != 0 {
		t.Errorf("no data: %v %+v", err, response)
	}

	repo = &rangeRepo{results: []tracking.ResultOrError[tracking.Series]{{Error: tracking.ErrTooManyRows}}}

	if _, err := Query(context.Background(), repo, request(day, day.Add(time.Hour), 10), nil); !errors.Is(err, spi.ErrDataBadRequest) {
		t.Errorf("too many rows: %v", err)
	}

	boom := errors.New("boom")
	repo = &rangeRepo{results: []tracking.ResultOrError[tracking.Series]{{Error: boom}}}

	if _, err := Query(context.Background(), repo, request(day, day.Add(time.Hour), 10), nil); !errors.Is(err, boom) {
		t.Errorf("another error: %v", err)
	}
}

func TestResponse_ScalesAColumnLeavesOutAnOptionalOneWithNoValuesAndMakesZeroAGapWhereAsked(t *testing.T) {
	s := series(2, []any{int64(2500000), int64(1500000)}, []any{nil, nil}, []any{0.0, 22.0})
	specs := []Spec{
		{Field: "Rtt", Name: "rtt", Unit: "ms", Scale: 1e-6}, {Field: "Humidity", Name: "humidity", Optional: true},
		{Field: "Setpoint", Name: "setpoint", ZeroIsGap: true},
	}

	response := Response(s, specs)

	if len(response.Columns) != 2 || response.Columns[0].Name != "rtt" || response.Columns[1].Name != "setpoint" {
		t.Fatalf("the optional column with no value is left out: %+v", response.Columns)
	}

	if rtt := response.Columns[0].Values; math.Abs(*rtt[0]-2.5) > 1e-9 || math.Abs(*rtt[1]-1.5) > 1e-9 {
		t.Errorf("nanoseconds as milliseconds: %v %v", *rtt[0], *rtt[1])
	}

	if setpoint := response.Columns[1].Values; setpoint[0] != nil || *setpoint[1] != 22 {
		t.Errorf("zero is a gap: %v", setpoint)
	}
}

func TestFloatAndNumbers_ConvertStoredNumbersAndTreatAnythingElseAsAGap(t *testing.T) {
	for _, value := range []any{float64(1), float32(1), int64(1), int32(1), int(1)} {
		if got, ok := Float(value); !ok || got != 1 {
			t.Errorf("%T", value)
		}
	}

	if _, ok := Float("1"); ok {
		t.Error("a string is not a number")
	}

	numbers, has := Numbers([]any{nil, 2.0, "x"})

	if !has || !math.IsNaN(numbers[0]) || numbers[1] != 2 || !math.IsNaN(numbers[2]) {
		t.Errorf("%v %v", numbers, has)
	}

	if _, has := Numbers([]any{nil}); has {
		t.Error("no value")
	}
}

func TestRowResponseCompletedAndFailed(t *testing.T) {
	response := RowResponse(day, []Scalar{{"a", "s", 1.5}, {"b", "", 2}})

	if len(response.Times) != 1 || response.Times[0] != float64(day.Unix()) || len(response.Columns) != 2 ||
		response.Columns[0].Name != "a" || response.Columns[0].Unit != "s" || *response.Columns[0].Values[0] != 1.5 || *response.Columns[1].Values[0] != 2 {
		t.Errorf("%+v", response)
	}

	if result := <-Completed(response); result.Err != nil || len(result.Response.Columns) != 2 {
		t.Errorf("%+v", result)
	}

	if result := <-Failed(spi.ErrDataNotFound); !errors.Is(result.Err, spi.ErrDataNotFound) {
		t.Errorf("%+v", result)
	}
}
