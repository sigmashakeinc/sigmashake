package config

import (
	"net/http"
	"os"
	"time"
)

func FleetAPIURL() string {
	return os.Getenv("SSG_FLEET_API_URL")
}

func HTTPClient(timeout time.Duration) *http.Client {
	return &http.Client{Timeout: timeout}
}
