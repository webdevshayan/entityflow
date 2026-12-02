// Command api is the EntityFlow backend. Locally it runs as a standard
// net/http server (`go run .`); in production Vercel routes /api/* to it
// (see vercel.json rewrites).
package main

import (
	"log"
	"net/http"
	"os"
)

// NewMux wires every API route in one place so routing stays flat and easy
// to audit. Go 1.22 pattern routing keeps method checks in the route table.
func NewMux() *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", HealthHandler)
	return mux
}

func main() {
	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}

	log.Printf("entityflow api listening on :%s", port)
	if err := http.ListenAndServe(":"+port, NewMux()); err != nil {
		log.Fatal(err)
	}
}
