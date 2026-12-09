package cli

import (
	"net/http"
	"sync"
	"time"
)

var (
	campusLocationOnce sync.Once
	campusLocation     *time.Location
	campusLocationErr  error
	campusHTTPClient   = &http.Client{Timeout: 8 * time.Second}
)

func shanghaiLocation() (*time.Location, error) {
	campusLocationOnce.Do(func() { campusLocation, campusLocationErr = time.LoadLocation(campusTimezone) })
	return campusLocation, campusLocationErr
}
