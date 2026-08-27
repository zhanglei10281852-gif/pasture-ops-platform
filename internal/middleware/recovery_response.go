package middleware

import (
	"bytes"
	"net/http"
	"sync"
)

type recoveryResponse struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func newRecoveryResponse() *recoveryResponse {
	return &recoveryResponse{header: make(http.Header)}
}

func (r *recoveryResponse) Header() http.Header { return r.header }

func (r *recoveryResponse) WriteHeader(status int) {
	if r.status == 0 {
		r.status = status
	}
}

func (r *recoveryResponse) Write(payload []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	return r.body.Write(payload)
}

func (r *recoveryResponse) fail() {
	r.header.Set("Content-Type", "application/json")
	r.status = http.StatusInternalServerError
	r.body.Reset()
	_, _ = r.body.WriteString(`{"error":{"code":"internal","message":"internal server error"}}`)
}

func (r *recoveryResponse) flush(target http.ResponseWriter) {
	for key, values := range r.header {
		for _, value := range values {
			target.Header().Add(key, value)
		}
	}
	status := r.status
	if status == 0 {
		status = http.StatusOK
	}
	target.WriteHeader(status)
	_, _ = target.Write(r.body.Bytes())
}

func (r *recoveryResponse) reset() {
	clear(r.header)
	r.status = 0
	r.body.Reset()
}

type recoveryResponsePool struct {
	mu   sync.Mutex
	slot *recoveryResponse
}

func newRecoveryResponsePool() *recoveryResponsePool { return &recoveryResponsePool{} }

func (p *recoveryResponsePool) borrow() *recoveryResponse {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.slot == nil {
		return newRecoveryResponse()
	}
	response := p.slot
	p.slot = nil
	return response
}

func (p *recoveryResponsePool) release(response *recoveryResponse) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.slot == nil {
		p.slot = response
	}
}
