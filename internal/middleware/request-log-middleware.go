package middleware

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"prime-erp-core/internal/requestcontext"
	"prime-erp-core/internal/utils"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/prime-solution-dev/prime-service-x/servicelog"
)

const logBodyLimit = 64 * 1024
const logTimeout = 2 * time.Second

func RequestLogMiddleware() gin.HandlerFunc {
	// เริ่มต้น MongoDB ครั้งเดียวตอนลงทะเบียน middleware
	cfg := servicelog.LoadFromEnv()
	enabled := cfg.Enabled
	if err := servicelog.Init(cfg); err != nil {
		log.Printf("[SERVICE LOG] disabled: %v", err)
		enabled = false
	}

	return func(c *gin.Context) {
		// STEP 1: เวลา Request เข้ามา
		startTime := time.Now()

		// STEP 2: Request ID และ Trace ID
		// สร้างใหม่ทุก request เพื่อไม่ให้อัปเดต log ผิดรายการเมื่อ client ส่ง ID ซ้ำ
		requestID := uuid.NewString()
		traceID := c.GetHeader("X-Trace-ID")
		if traceID == "" {
			traceID = requestID
		}
		c.Set("request_id", requestID)
		c.Request = c.Request.WithContext(requestcontext.WithTraceID(c.Request.Context(), traceID))
		c.Header("X-Request-ID", requestID)
		c.Header("X-Trace-ID", traceID)
		if !enabled {
			c.Next()
			return
		}

		// STEP 3: อ่านสำเนา body แบบจำกัดขนาด โดย handler ยังอ่านข้อมูลเดิมได้ครบ
		var requestBody interface{}
		if c.Request.Body != nil {
			original := c.Request.Body
			reader := bufio.NewReaderSize(original, logBodyLimit+1)
			data, err := reader.Peek(logBodyLimit + 1)
			c.Request.Body = &logRequestBody{Reader: reader, Closer: original}
			if err != nil && err != io.EOF {
				requestBody = "[body omitted: read error]"
			} else {
				requestBody = safeLogBody(data)
			}
		}
		// STEP 4: ข้อมูล Service และ User
		logID := uuid.NewString()
		serviceName := cfg.ServiceName
		user := c.GetString("user")
		scheme := "http"
		if c.Request.TLS != nil {
			scheme = "https"
		}
		baseURL := scheme + "://" + c.Request.Host
		endpoint := c.Request.URL.Path
		method := c.Request.Method

		// STEP 5: INBOUND LOG → สร้างรายการใน MongoDB สถานะ PROCESS
		ctx, cancel := context.WithTimeout(context.WithoutCancel(c.Request.Context()), logTimeout)
		utils.CreateInboundLog(ctx, utils.InboundLog{
			ID:          logID,
			TraceID:     traceID,
			RequestID:   requestID,
			Service:     serviceName,
			BaseURL:     baseURL,
			Endpoint:    endpoint,
			Method:      method,
			RequestBody: requestBody,
			User:        user,
		})
		cancel()

		// STEP 6: เก็บสำเนา Response ที่ handler ส่งกลับให้ client
		writer := &logResponseWriter{ResponseWriter: c.Writer}
		c.Writer = writer

		// เตรียมบันทึกขาออก แม้ handler เกิด panic แล้วให้ Gin Recovery จัดการต่อ
		defer func() {
			if panicValue := recover(); panicValue != nil {
				writeOutboundLog(c, requestID, startTime, writer, http.StatusInternalServerError)
				panic(panicValue)
			}
		}()

		// STEP 7: เรียก Auth → Handler → Business Service
		// ใช้ c.Next() แทน serviceFunc(...) ในตัวอย่าง log.go
		c.Next()

		// STEP 8: OUTBOUND LOG → อัปเดตรายการเดิมใน MongoDB ด้วย requestID
		writeOutboundLog(c, requestID, startTime, writer, writer.Status())
	}
}

// เตรียมข้อมูลขาออก ทั้ง SUCCESS และ ERROR
func writeOutboundLog(c *gin.Context, requestID string, startTime time.Time, writer *logResponseWriter, httpStatus int) {
	responseBody := safeLogBody(writer.body.Bytes())
	durationMs := time.Since(startTime).Milliseconds()
	status := "SUCCESS"
	errorMessage := ""
	if httpStatus >= http.StatusBadRequest {
		status = "ERROR"
		// ใช้ข้อความตาม HTTP status เพื่อไม่คัดลอกข้อมูลลับจาก error ลง log
		errorMessage = http.StatusText(httpStatus)
	}

	ctx, cancel := context.WithTimeout(context.WithoutCancel(c.Request.Context()), logTimeout)
	defer cancel()
	utils.CreateOutboundLog(ctx, utils.OutboundLog{
		RequestID:  requestID,
		Response:   responseBody,
		HTTPStatus: httpStatus,
		Status:     status,
		Error:      errorMessage,
		DurationMs: durationMs,
	})
}

type logRequestBody struct {
	io.Reader
	io.Closer
}

type logResponseWriter struct {
	gin.ResponseWriter
	body bytes.Buffer
}

func (w *logResponseWriter) Write(data []byte) (int, error) {
	n, err := w.ResponseWriter.Write(data)
	// เก็บเพิ่มหนึ่ง byte เพื่อรู้ว่า body ใหญ่เกินขนาดที่กำหนด
	remaining := logBodyLimit + 1 - w.body.Len()
	if remaining > 0 {
		w.body.Write(data[:min(n, remaining)])
	}
	return n, err
}

func (w *logResponseWriter) WriteString(data string) (int, error) {
	return w.Write([]byte(data))
}

func safeLogBody(data []byte) interface{} {
	if len(data) == 0 {
		return nil
	}
	if len(data) > logBodyLimit {
		return "[body omitted: exceeds 64 KiB]"
	}
	var value interface{}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if !json.Valid(data) || decoder.Decode(&value) != nil {
		return "[body omitted: non-JSON]"
	}
	redactLogValue(value)
	return value
}

func redactLogValue(value interface{}) {
	switch value := value.(type) {
	case map[string]interface{}:
		for key, child := range value {
			normalized := strings.NewReplacer("_", "", "-", "", " ", "").Replace(strings.ToLower(key))
			if strings.Contains(normalized, "password") || strings.Contains(normalized, "token") ||
				strings.Contains(normalized, "secret") || normalized == "authorization" ||
				normalized == "otp" || normalized == "pin" || normalized == "apikey" || normalized == "cookie" || normalized == "setcookie" {
				value[key] = "[REDACTED]"
			} else {
				redactLogValue(child)
			}
		}
	case []interface{}:
		for _, child := range value {
			redactLogValue(child)
		}
	}
}
