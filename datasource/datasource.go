// Package datasource has what the data sources that chart a field of an entity's history have in common: the columns a source
// answers with, the query for them over a range, which falls back from the rows as they are stored to equal buckets when there are
// more of them than the requester can use, and the response in the shape of every data source.
package datasource

import (
	"context"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/avanha/pmaas-spi"
	"github.com/avanha/pmaas-spi/tracking"
)

// Spec describes a column of a data source's response: the field of the entity's history it reads, the column's name and unit, and
// how a bucket of it is made.
type Spec struct {
	Field string
	Name  string
	Unit  string
	// Optional leaves the column out when no row has a value (a sensor that has no humidity, or no battery, stores none).
	Optional bool
	// Last is whether the field is stored when it changes, which a bucket can only answer with its last value: an average of it is
	// not defined, and the history refuses to compute one.
	Last bool
	// ZeroIsGap is whether a value of zero is a gap: a setpoint of zero was never set, only not known.
	ZeroIsGap bool
	// Aggregate is how a bucket of the field is made, if not by the average: the lowest of an RTT's lowest, for one.
	Aggregate tracking.Aggregate
	// Scale multiplies the value, to change its unit: a duration stored in nanoseconds is a number of milliseconds with 1e-6. Zero
	// leaves the value as it is.
	Scale float64
}

// Steps are the bucket widths a graph is grouped by, smallest first. A day is the largest: a range that needs more is shown with
// a day for each bucket, and the request's MaxPoints is not kept.
var Steps = []time.Duration{time.Minute, 5 * time.Minute, 15 * time.Minute, time.Hour, 6 * time.Hour, 24 * time.Hour}

// Query reads the columns over the requested range. It returns the rows as they are stored if they are no more than the requester
// can use, and otherwise rows grouped into equal buckets: a bucket with no rows is empty, and nothing is interpolated (see 3.11 of
// the entity history spec). An entity with no repo, or no history in the range, has an empty response.
func Query(ctx context.Context, repo tracking.TrackableHistoryRepo, request spi.DataRequest, specs []Spec) (spi.DataResponse, error) {
	if repo == nil {
		return spi.DataResponse{}, nil
	}

	series, err := rangeOf(ctx, repo, request, specs, tracking.Bucket{})

	// A raw result that fills the limit is taken as cut off, whatever the repo says: a repo that cannot tell would otherwise show the
	// first rows of a long range as if they were all of it. Rows that happen to fill the limit exactly are bucketed, which costs one
	// more query and shows the same data.
	if err == nil && (series.Truncated || len(series.Times) >= request.MaxPoints) {
		series, err = rangeOf(ctx, repo, request, specs, BucketFor(request))
	}

	if errors.Is(err, tracking.ErrNoData) {
		return spi.DataResponse{}, nil
	}

	if errors.Is(err, tracking.ErrTooManyRows) {
		return spi.DataResponse{}, fmt.Errorf("%w: %v", spi.ErrDataBadRequest, err)
	}

	if err != nil {
		return spi.DataResponse{}, err
	}

	return Response(series, specs), nil
}

func rangeOf(
	ctx context.Context, repo tracking.TrackableHistoryRepo, request spi.DataRequest, specs []Spec, bucket tracking.Bucket) (tracking.Series, error) {
	fields := make([]tracking.SeriesField, len(specs))

	for i, spec := range specs {
		fields[i] = tracking.SeriesField{Field: spec.Field}

		if bucket.IsZero() {
			continue
		}

		switch {
		case spec.Last:
			fields[i].Aggregate = tracking.AggregateLast
		case spec.Aggregate != 0:
			fields[i].Aggregate = spec.Aggregate
		default:
			fields[i].Aggregate = tracking.AggregateAvg
		}
	}

	query := tracking.RangeQuery{From: request.From, To: request.To, Fields: fields, Bucket: bucket}

	if bucket.IsZero() {
		query.Limit = request.MaxPoints
	}

	result := repo.Range(ctx, query)

	return result.Result, result.Error
}

// BucketFor is the bucket for a request: the smallest step that makes no more than MaxPoints of the range, by the calendar day
// when that is a day and the request has a time zone a database can use.
func BucketFor(request spi.DataRequest) tracking.Bucket {
	width := Steps[len(Steps)-1]
	needed := request.To.Sub(request.From) / time.Duration(request.MaxPoints)

	for _, step := range Steps {
		if step >= needed {
			width = step

			break
		}
	}

	if width == 24*time.Hour && request.Location != nil && request.Location != time.Local && request.Location.String() != "Local" {
		return tracking.Bucket{CalendarDay: true, TimeZone: request.Location.String()}
	}

	return tracking.Bucket{Width: width}
}

// Response is the response of a source for the series its columns were read as. A column the specs make optional is left out if no
// row had a value.
func Response(series tracking.Series, specs []Spec) spi.DataResponse {
	times := make([]float64, len(series.Times))

	for i, t := range series.Times {
		times[i] = float64(t.UnixNano()) / 1e9
	}

	response := spi.DataResponse{Times: times}

	for i, spec := range specs {
		if i >= len(series.Columns) {
			break
		}

		values, hasValue := Numbers(series.Columns[i].Values)

		if spec.ZeroIsGap {
			hasValue = false

			for j, value := range values {
				if value == 0 {
					values[j] = math.NaN()
				} else if !math.IsNaN(value) {
					hasValue = true
				}
			}
		}

		if spec.Scale != 0 {
			for j := range values {
				values[j] *= spec.Scale
			}
		}

		if !hasValue && spec.Optional {
			continue
		}

		response.Columns = append(response.Columns, spi.DataColumn{Name: spec.Name, Unit: spec.Unit, Values: spi.Values(values)})
	}

	return response
}

// Numbers converts a column of stored values to numbers, a gap being NaN, and says whether it had any value.
func Numbers(values []any) (converted []float64, hasValue bool) {
	converted = make([]float64, len(values))

	for i, value := range values {
		number, ok := Float(value)

		if !ok {
			converted[i] = math.NaN()

			continue
		}

		converted[i] = number
		hasValue = true
	}

	return converted, hasValue
}

// Float is a stored number as a float64, or false if the value is not a number.
func Float(value any) (float64, bool) {
	switch v := value.(type) {
	case float64:
		return v, true
	case float32:
		return float64(v), true
	case int64:
		return float64(v), true
	case int32:
		return float64(v), true
	case int:
		return float64(v), true
	default:
		return 0, false
	}
}
