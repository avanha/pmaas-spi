package spi

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"sync"
	"time"
)

// EntityRoutePrefix is the prefix of the server's own routes for a single entity: the page at EntityRoutePrefix + id, and the
// data for its charts at EntityRoutePrefix + id + "/data". They are the server's, not a plugin's, so they are not under
// PluginRoutePrefix.
const EntityRoutePrefix = "/entity/"

// EntityPath is the path of the page of an entity. An entity's id can contain slashes (it begins with the path of the plugin's package),
// which is why it is escaped: a slash in the id must not be taken for a separator of the path. The server finds the entity by the
// id as it was before it was escaped.
func EntityPath(entityId string) string {
	return EntityRoutePrefix + url.PathEscape(entityId)
}

// EntityDataPath is the path of a data source of an entity (see IPMAASContainer.RegisterEntityDataSource), without the other
// parameters of a request.
func EntityDataPath(entityId string, source string) string {
	return EntityPath(entityId) + "/data?source=" + url.QueryEscape(source)
}

// EntityDetail is what a detail renderer (see IPMAASContainer.RegisterEntityDetailRenderer) is given: the entity's view value,
// the same one its list renderer gets, with the entity's PMAAS id and name, which the value alone does not carry and which a
// page's charts need to ask for their data.
type EntityDetail struct {
	EntityId string
	Name     string
	Value    any
}

// DataRequest is a request for a data source (see IPMAASContainer.RegisterEntityDataSource), already checked by the server.
type DataRequest struct {
	// Context is done when the requester goes away or the request times out. A query must pass it on to whatever it calls.
	Context context.Context

	// Source is the name of the data source asked for.
	Source string

	// From and To are the range asked for, within the server's limits. They are instants.
	From time.Time
	To   time.Time

	// MaxPoints is how many points the requester can use, within the server's limits. A source that has more rows than this in
	// the range groups them into buckets; one that has no more returns its rows as they are.
	MaxPoints int

	// Location is the time zone for calendar boundaries: the one asked for by the requester, or the server's.
	Location *time.Location
}

// DataColumn is one named series of a DataResponse. A nil value is a gap: nothing was measured there.
type DataColumn struct {
	Name   string     `json:"name"`
	Unit   string     `json:"unit,omitempty"`
	Values []*float64 `json:"values"`
}

// DataResponse is the answer of a data source: columnar, so that a chart library can use it as it is. Times is UTC epoch
// seconds, which may have a fraction, and every column has one value for each of them.
type DataResponse struct {
	Times   []float64    `json:"times"`
	Columns []DataColumn `json:"columns"`
	// Labels is a text for each of the times, for a source whose rows are named and not only measured, such as the address that an
	// interface changed to. It is left out of the answer when the source has none; if it has any, it has one for each time.
	Labels []string `json:"labels,omitempty"`
}

// DataResult is the outcome of a data query: a response, or why there is none.
type DataResult struct {
	Response DataResponse
	Err      error
}

// ErrDataBadRequest marks a data request that asks for something a source cannot give, such as a range it does not
// support. The server answers it with a 400. Wrap it with the reason.
var ErrDataBadRequest = errors.New("bad data request")

// ErrDataNotFound marks a data request for an entity the plugin does not have, or a source it does not offer for it. The server
// answers it with a 404.
var ErrDataNotFound = errors.New("no such entity or data source")

// EntityDataSourceFunc starts a data query for an entity of the type it was registered for, and returns a channel on which the
// result will arrive.
//
// It runs on the registering plugin's goroutine, so it may read the plugin's state (to find the entity, and what the query
// needs of it) without locking, and it must return at once, without waiting for the database: it starts the query on a
// goroutine of its own, which StartDataQuery does. The channel must have room for the one result, so that a query whose
// requester has gone away does not block, and must get exactly one result or be closed without one, which the server treats as a
// failure. A plugin that is stopping waits for the queries it started.
type EntityDataSourceFunc func(entityId string, request DataRequest) <-chan DataResult

// StartDataQuery runs query on a goroutine of its own, counted in workers so that the plugin can wait for it when it stops, and
// returns the channel its result will be sent on. It is how an EntityDataSourceFunc starts its query. A panic in the query is
// recovered into an error result: a panic in a goroutine of this kind would otherwise end the whole process.
//
// ctx is the request's context, passed on to query. workers is the plugin's wait group, and must be incremented here, on the
// plugin's goroutine, before the plugin could be waiting on it, which is why the caller has to be on that goroutine.
func StartDataQuery(
	ctx context.Context, workers *sync.WaitGroup, query func(ctx context.Context) (DataResponse, error)) <-chan DataResult {
	// Room for the one result: the query's goroutine never blocks, even if nobody is receiving any more.
	resultCh := make(chan DataResult, 1)

	workers.Add(1)

	go func() {
		defer workers.Done()
		defer close(resultCh)

		resultCh <- runDataQuery(ctx, query)
	}()

	return resultCh
}

func runDataQuery(ctx context.Context, query func(ctx context.Context) (DataResponse, error)) (result DataResult) {
	defer func() {
		if r := recover(); r != nil {
			result = DataResult{Err: fmt.Errorf("the data query panicked: %v", r)}
		}
	}()

	response, err := query(ctx)

	return DataResult{Response: response, Err: err}
}

// Values makes a column's values from numbers and gaps: NaN is a gap.
func Values(numbers []float64) []*float64 {
	values := make([]*float64, len(numbers))

	for i := range numbers {
		if numbers[i] == numbers[i] {
			value := numbers[i]
			values[i] = &value
		}
	}

	return values
}
