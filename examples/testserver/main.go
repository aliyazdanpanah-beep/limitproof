// Command testserver is a local server for trying limitproof. It allows 100
// requests per minute and then answers 429.
package main

import (
	"log"
	"net/http"
	"sync"
	"time"
)

func main() {
	var mu sync.Mutex
	var windowStart time.Time
	count := 0
	handler := func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		if time.Since(windowStart) >= time.Minute {
			windowStart, count = time.Now(), 0
		}
		count++
		limited := count > 100
		mu.Unlock()
		if limited {
			w.Header().Set("Retry-After", "60")
			http.Error(w, `{"error":"rate limit exceeded"}`, http.StatusTooManyRequests)
			return
		}
		w.Write([]byte("ok\n"))
	}
	log.Println("test server on http://127.0.0.1:8080")
	server := &http.Server{Addr: "127.0.0.1:8080", Handler: http.HandlerFunc(handler), ReadHeaderTimeout: 5 * time.Second}
	log.Fatal(server.ListenAndServe())
}
