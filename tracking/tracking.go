package tracking

import (
	"reflect"
	"time"
)

const ModePoll = 1
const ModePush = 2

type InsertArgFactoryFunc func(*any) ([]any, error)

// RestoreFunc is the counterpart of InsertArgFactoryFunc, used when a sample is read back from history. The tracked
// struct has been filled from the stored columns by reflection, as far as their types allow. The function completes
// it: it sets the fields that reflection cannot (a slice that was stored as joined text, a flag that was derived when
// the row was written) and may replace the value. row holds the raw stored values by field name, nil where a value
// was NULL.
type RestoreFunc func(sample *any, row map[string]any) error

type Schema struct {
	DataStructType     reflect.Type
	InsertArgFactoryFn InsertArgFactoryFunc
	// RestoreFn is optional. Without it, only fields that reflection can fill are restored.
	RestoreFn RestoreFunc
}

type Config struct {
	Name                string
	TrackingMode        int
	PollIntervalSeconds int
	Schema              Schema
}

type DataSample struct {
	LastUpdateTime time.Time
	Data           any
}

func (tc *Config) Clone() Config {
	return *tc
}

type Trackable interface {
	TrackingConfig() Config
	Data() DataSample
}

var TrackableType = reflect.TypeOf((*Trackable)(nil)).Elem()

type ResultOrError[T any] struct {
	Error  error
	Result T
}

type HistoryAwareTrackable interface {
	Trackable
	SetHistoryRepo(TrackableHistoryRepo) error
}
