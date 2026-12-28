package datasource

import (
	"time"

	"github.com/avanha/pmaas-spi"
)

// Scalar is a value of a block of stats: the name of its column, its unit, and the number.
type Scalar struct {
	Name  string
	Unit  string
	Value float64
}

// EpochSeconds is a time as the UTC epoch seconds, with a fraction, that a response's times and time columns are.
func EpochSeconds(t time.Time) float64 {
	return float64(t.UnixNano()) / 1e9
}

// RowResponse is the response of a source that answers with one row of numbers, at the time given.
func RowResponse(at time.Time, values []Scalar) spi.DataResponse {
	response := spi.DataResponse{Times: []float64{EpochSeconds(at)}}

	for _, value := range values {
		number := value.Value
		response.Columns = append(response.Columns, spi.DataColumn{Name: value.Name, Unit: value.Unit, Values: []*float64{&number}})
	}

	return response
}

// Completed is the channel of a data query that is already done, with its response.
func Completed(response spi.DataResponse) <-chan spi.DataResult {
	resultCh := make(chan spi.DataResult, 1)
	resultCh <- spi.DataResult{Response: response}
	close(resultCh)

	return resultCh
}

// Failed is the channel of a data query that failed before it started, such as for an entity or source the plugin does not have
// (spi.ErrDataNotFound).
func Failed(err error) <-chan spi.DataResult {
	resultCh := make(chan spi.DataResult, 1)
	resultCh <- spi.DataResult{Err: err}
	close(resultCh)

	return resultCh
}
