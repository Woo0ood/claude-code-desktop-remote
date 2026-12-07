package httpapi

import (
	"math"
	"net/http"
	"sync"
	"time"

	"ccdr/internal/auth"
)

const (
	writeBurst              = 60
	writeRefill             = time.Second
	maxUploadBytes          = 95 << 20
	deviceUploadBytes       = 256 << 20
	deviceUploadWindow      = time.Hour
	deviceUploadsInFlight   = 2
	uploadReadTimeout       = 10 * time.Minute
	maxSendTextUnits        = 2_000_000
	maxSendAttachments      = 16
	devicePendingSends      = 100
	devicePushSubscriptions = 4
	dialogAttemptTTL        = 24 * time.Hour
)

type deviceBucket struct {
	tokens float64
	at     time.Time
}

type deviceBuckets struct {
	mu        sync.Mutex
	buckets   map[string]deviceBucket
	nextSweep time.Time
}

// take refills one token per interval, up to burst, for each authenticated device.
func (b *deviceBuckets) take(id string, now time.Time, burst int, interval time.Duration) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.buckets == nil {
		b.buckets = make(map[string]deviceBucket)
	}
	if !now.Before(b.nextSweep) {
		fullAfter := time.Duration(burst) * interval
		for id, bucket := range b.buckets {
			if now.Sub(bucket.at) >= fullAfter {
				delete(b.buckets, id)
			}
		}
		b.nextSweep = now.Add(time.Minute)
	}
	bucket, ok := b.buckets[id]
	if ok {
		bucket.tokens = math.Min(float64(burst), bucket.tokens+float64(now.Sub(bucket.at))/float64(interval))
	} else {
		bucket.tokens = float64(burst)
	}
	bucket.at = now
	allowed := bucket.tokens >= 1
	if allowed {
		bucket.tokens--
	}
	b.buckets[id] = bucket
	return allowed
}

func (b *deviceBuckets) limit(next http.HandlerFunc, burst int, interval time.Duration) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		device, ok := auth.DeviceFromContext(r.Context())
		if ok && !b.take(device.ID, time.Now(), burst, interval) {
			w.Header().Set("Retry-After", "1")
			apiError(w, http.StatusTooManyRequests, "RATE_LIMITED")
			return
		}
		next(w, r)
	}
}

func (a *ReadAPI) allowPhoneLog(r *http.Request) bool {
	device, ok := auth.DeviceFromContext(r.Context())
	return ok && a.logLimit.take(device.ID, time.Now(), 4, 15*time.Second)
}
