package objects_test

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/kgh852/link/internal/objects"
)

type recorder struct {
	mu          sync.Mutex
	inFlight    int
	maxInFlight int
	partSizes   []int64
	checksums   []string
}

func (rec *recorder) wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		isPart := r.Method == http.MethodPut && r.URL.Query().Has("partNumber")
		rec.mu.Lock()
		for name := range r.Header {
			if strings.HasPrefix(strings.ToLower(name), "x-amz-checksum") || strings.EqualFold(name, "x-amz-sdk-checksum-algorithm") {
				rec.checksums = append(rec.checksums, name)
			}
		}
		if isPart {
			rec.inFlight++
			rec.maxInFlight = max(rec.maxInFlight, rec.inFlight)
			rec.partSizes = append(rec.partSizes, r.ContentLength)
		}
		rec.mu.Unlock()
		if isPart {
			time.Sleep(200 * time.Millisecond)
		}
		next.ServeHTTP(w, r)
		if isPart {
			rec.mu.Lock()
			rec.inFlight--
			rec.mu.Unlock()
		}
	})
}

func TestPutUsesConfiguredPartsWithoutChecksums(t *testing.T) {
	endpoint := testEndpoint(t)
	sharedBucket(t, endpoint)
	target, err := url.Parse(endpoint)
	if err != nil {
		t.Fatal(err)
	}
	rec := &recorder{}
	proxy := httptest.NewServer(rec.wrap(httputil.NewSingleHostReverseProxy(target)))
	t.Cleanup(proxy.Close)
	client := objects.NewClient(objects.Options{Endpoint: proxy.URL, Region: "us-east-1", AccessKey: "a", SecretKey: "b", PathStyle: true})

	err = objects.New(client, testBucket, objects.Upload{PartSize: 6 * mib, Concurrency: 3}).Put(t.Context(), uuid.NewString()+"/big", bytes.NewReader(make([]byte, 30*mib)), "application/octet-stream")
	if err != nil {
		t.Fatal(err)
	}

	if len(rec.partSizes) != 5 || rec.partSizes[0] != 6*mib {
		t.Errorf("part sizes = %v, want 5 parts of the configured 6 MiB", rec.partSizes)
	}
	if rec.maxInFlight != 3 {
		t.Errorf("max parts in flight = %d, want the configured 3", rec.maxInFlight)
	}
	if len(rec.checksums) != 0 {
		t.Errorf("checksum headers sent: %v", rec.checksums)
	}
}
