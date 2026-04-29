package domain

import (
	"time"

	"github.com/moznion/go-optional"
)

type Status string

const (
	StatusInProgress Status = "IN_PROGRESS"
	StatusCompleted  Status = "COMPLETED"
	StatusFailed     Status = "FAILED"
)

type RequestKey struct {
	Namespace string
	Name      string
}

type RequestMeta struct {
	Key         RequestKey
	Fingerprint string
}

type Response struct {
	RawData []byte
}

type Record struct {
	Meta      RequestMeta
	Status    Status
	Response  optional.Option[Response]
	CreatedAt time.Time
	Version   int
}

func NewRecord(meta RequestMeta, now time.Time) Record {
	return Record{
		Meta:      meta,
		Status:    StatusInProgress,
		CreatedAt: now,
		Version:   0,
	}
}

func (r *Record) SetResponse(response Response) {
	r.Status = StatusCompleted
	r.Response = optional.Some(response)
	r.Version++
}

func (r *Record) MarkFailed(reason error) {
	r.Status = StatusFailed
	r.Response = optional.Some(Response{RawData: []byte(reason.Error())})
	r.Version++
}
