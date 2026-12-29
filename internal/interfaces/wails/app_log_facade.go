package wails

import (
	observabilitydomain "portico/internal/observability/domain"
)

type AppLogTailer interface {
	Tail(offset int64, maxLines int, level string, keyword string) (observabilitydomain.AppLogChunk, error)
}

type AppLogFacade struct {
	tailer AppLogTailer
}

func NewAppLogFacade(tailer AppLogTailer) *AppLogFacade {
	return &AppLogFacade{tailer: tailer}
}

func (f *AppLogFacade) TailAppLog(offset int64, maxLines int, level string, keyword string) (observabilitydomain.AppLogChunk, error) {
	return f.tailer.Tail(offset, maxLines, level, keyword)
}
