package spi_test

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"strings"
	"sync"
	"testing"
	"time"

	spi "github.com/avanha/pmaas-spi"
)

func receive(t *testing.T, ch <-chan spi.DataResult) (spi.DataResult, bool) {
	t.Helper()

	select {
	case result, ok := <-ch:
		return result, ok
	case <-time.After(2 * time.Second):
		t.Fatal("no result")

		return spi.DataResult{}, false
	}
}

func TestStartDataQuery_SendsTheResultOfTheQueryAndCloses(t *testing.T) {
	var workers sync.WaitGroup
	want := spi.DataResponse{Times: []float64{1, 2}}

	ch := spi.StartDataQuery(context.Background(), &workers, func(context.Context) (spi.DataResponse, error) {
		return want, nil
	})

	result, ok := receive(t, ch)

	if !ok || result.Err != nil || len(result.Response.Times) != 2 {
		t.Fatalf("unexpected result %+v %v", result, ok)
	}

	if _, ok := receive(t, ch); ok {
		t.Error("exactly one result is sent, then the channel is closed")
	}

	workers.Wait()
}

func TestStartDataQuery_PassesTheErrorOfTheQuery(t *testing.T) {
	var workers sync.WaitGroup
	failure := errors.New("database gone")

	ch := spi.StartDataQuery(context.Background(), &workers, func(context.Context) (spi.DataResponse, error) {
		return spi.DataResponse{}, failure
	})

	if result, _ := receive(t, ch); !errors.Is(result.Err, failure) {
		t.Errorf("expected the query's error, got %v", result.Err)
	}
}

func TestStartDataQuery_APanicBecomesAnErrorResultNotACrash(t *testing.T) {
	var workers sync.WaitGroup

	ch := spi.StartDataQuery(context.Background(), &workers, func(context.Context) (spi.DataResponse, error) {
		panic("boom")
	})

	result, _ := receive(t, ch)

	if result.Err == nil {
		t.Fatal("expected an error")
	}

	workers.Wait() // The worker is counted out even though it panicked.
}

func TestStartDataQuery_GivesTheQueryTheRequestContext(t *testing.T) {
	var workers sync.WaitGroup
	ctx, cancel := context.WithCancel(context.Background())
	started := make(chan struct{})

	ch := spi.StartDataQuery(ctx, &workers, func(ctx context.Context) (spi.DataResponse, error) {
		close(started)
		<-ctx.Done()

		return spi.DataResponse{}, ctx.Err()
	})

	<-started
	cancel()

	if result, _ := receive(t, ch); !errors.Is(result.Err, context.Canceled) {
		t.Errorf("a canceled request cancels its query, got %v", result.Err)
	}
}

func TestStartDataQuery_IsCountedInTheWaitGroupUntilItEnds(t *testing.T) {
	var workers sync.WaitGroup
	release := make(chan struct{})

	spi.StartDataQuery(context.Background(), &workers, func(context.Context) (spi.DataResponse, error) {
		<-release

		return spi.DataResponse{}, nil
	})

	waited := make(chan struct{})

	go func() {
		workers.Wait()
		close(waited)
	}()

	select {
	case <-waited:
		t.Fatal("a plugin that waits for its workers must wait for the query")
	case <-time.After(50 * time.Millisecond):
	}

	close(release)

	select {
	case <-waited:
	case <-time.After(2 * time.Second):
		t.Fatal("the query ended but was not counted out")
	}
}

func TestStartDataQuery_DoesNotBlockWhenNobodyReceives(t *testing.T) {
	var workers sync.WaitGroup

	spi.StartDataQuery(context.Background(), &workers, func(context.Context) (spi.DataResponse, error) {
		return spi.DataResponse{}, nil
	})

	done := make(chan struct{})

	go func() {
		workers.Wait()
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("a query nobody receives from must still end")
	}
}

func TestValues_NaNIsAGap(t *testing.T) {
	values := spi.Values([]float64{1.5, math.NaN(), 0})

	if values[0] == nil || *values[0] != 1.5 || values[1] != nil || values[2] == nil || *values[2] != 0 {
		t.Errorf("unexpected values %v", values)
	}
}

func TestEntityPath_EscapesTheSlashesOfAnId(t *testing.T) {
	id := "github.com/avanha/pmaas-plugin-environment_environment_WirelessThermometer_1"

	if got := spi.EntityPath(id); got != "/entity/github.com%2Favanha%2Fpmaas-plugin-environment_environment_WirelessThermometer_1" {
		t.Errorf("unexpected path %s", got)
	}

	if got := spi.EntityDataPath("a b/c", "climate"); got != "/entity/a%20b%2Fc/data?source=climate" {
		t.Errorf("unexpected path %s", got)
	}
}

func TestDataResponse_LabelsAreInTheAnswerOnlyWhenThereAreSome(t *testing.T) {
	without, err := json.Marshal(spi.DataResponse{Times: []float64{1}, Columns: []spi.DataColumn{}})

	if err != nil || strings.Contains(string(without), "labels") {
		t.Errorf("a response with no labels is as it was: %v %s", err, without)
	}

	with, err := json.Marshal(spi.DataResponse{Times: []float64{1, 2}, Columns: []spi.DataColumn{}, Labels: []string{"10.0.0.1", "10.0.0.2"}})

	if err != nil || !strings.Contains(string(with), `"labels":["10.0.0.1","10.0.0.2"]`) {
		t.Errorf("labels, a text for each time: %v %s", err, with)
	}
}
