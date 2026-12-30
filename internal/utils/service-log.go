package utils

import (
	"context"
	"log"

	"github.com/prime-solution-dev/prime-service-x/servicelog"
)

// =========================================================
// INBOUND LOG
// Request ที่เข้ามายัง Service
// =========================================================
type InboundLog struct {
	ID          string
	TraceID     string
	RequestID   string
	Service     string
	BaseURL     string
	Endpoint    string
	Method      string
	RequestBody interface{}
	User        string
}

func CreateInboundLog(
	ctx context.Context,
	data InboundLog,
) {
	logEntry := servicelog.ServiceLog{
		ID:        data.ID,
		TraceID:   data.TraceID,
		RequestID: data.RequestID,
		Service:   data.Service,
		BaseURL:   data.BaseURL,
		Endpoint:  data.Endpoint,
		Method:    data.Method,
		Request:   data.RequestBody,
		User:      data.User,
	}

	if err := servicelog.Create(ctx, logEntry); err != nil {
		log.Printf(
			"[SERVICE LOG] CREATE INBOUND ERROR: %v",
			err,
		)
		return
	}

}

// =========================================================
// OUTBOUND LOG
// Response ที่ออกจาก Service
// =========================================================
type OutboundLog struct {
	RequestID  string
	Response   interface{}
	HTTPStatus int
	Status     string
	Error      string
	DurationMs int64
}

func CreateOutboundLog(
	ctx context.Context,
	data OutboundLog,
) {
	if err := servicelog.Update(
		ctx,
		data.RequestID,
		data.Response,
		data.HTTPStatus,
		data.Status,
		data.Error,
		data.DurationMs,
	); err != nil {
		log.Printf(
			"[SERVICE LOG] CREATE OUTBOUND ERROR: %v",
			err,
		)
		return
	}

}
