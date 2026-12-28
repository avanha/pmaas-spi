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
	Name         string
	TrackingMode int
	// PollIntervalSeconds is how often a polled entity (ModePoll) is sampled.
	PollIntervalSeconds int
	Schema              Schema

	// CarryForwardLimit is how long a value is carried forward past the row that has it. When a range is bucketed, a bucket with no row
	// of its own gets the previous value of each column, as long as the last row with a value is no older than this when the bucket
	// starts; after that the bucket is empty, which is no data. It is for an entity whose rows are further apart than the buckets, for
	// example one that writes only when something changes: give it its guaranteed row interval, and a little more. A zero value
	// carries nothing forward, so an empty bucket is empty.
	CarryForwardLimit time.Duration

	// The following apply to ModePush only. A zero value takes the history provider's own default.
	//
	// PushDebounce is how long after a change is signaled the entity is sampled, restarted by each further signal, so
	// that changes that arrive close together (an attribute at a time, in separate messages) make one row.
	PushDebounce time.Duration
	// PushMaxWait is the longest a row is held back by a stream of signals that keeps restarting the debounce.
	PushMaxWait time.Duration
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

// ChangeSignal is what a history provider hands a push-tracked entity (ModePush) so that the entity can say that its tracked
// data has changed and should be sampled. It carries no data: the provider reads the entity's Data when it samples. Signal
// never blocks, may be called from any goroutine, and may be called often: signals that arrive while one is waiting to be
// handled are coalesced into it.
type ChangeSignal interface {
	Signal()
}

// PushTrackable is a Trackable that is sampled when it says it has changed, not at an interval (ModePush). The provider
// calls SetChangeSignal when it takes the entity on, on the entity's own goroutine, and may call it with nil when it lets
// the entity go. An entity must tolerate both. It should signal only when what it has is current, never while it holds its updates for a restore.
type PushTrackable interface {
	Trackable
	SetChangeSignal(ChangeSignal) error
}

type HistoryAwareTrackable interface {
	Trackable
	SetHistoryRepo(TrackableHistoryRepo) error
}
