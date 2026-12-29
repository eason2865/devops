// Command probe checks local demo liveness and database readiness independently.
package main

import (
	"fmt"
	"net/http"
	"os"
	"time"
)

func check(base string) error {
	c := http.Client{Timeout: 2 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	for _, path := range []string{"/livez", "/readyz"} {
		res, err := c.Get(base + path)
		if err != nil {
			return fmt.Errorf("%s unavailable: %w", path, err)
		}
		res.Body.Close()
		if res.StatusCode != 204 {
			return fmt.Errorf("%s returned %d", path, res.StatusCode)
		}
	}
	return nil
}
func main() {
	if err := check("http://127.0.0.1:8080"); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Println("local API live, build storage ready")
}
