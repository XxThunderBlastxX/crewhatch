// Command fake-accounts runs a pretend Google on :4030 and a pretend mail server
// on :4031 that prints what it gets. See README.md for the settings.
package main

import (
	"fmt"
	"log"
	"net"
	"net/http"

	"github.com/crewhatch/crewhatch/e2e/pretend"
)

func main() {
	l, err := net.Listen("tcp", "127.0.0.1:4031")
	if err != nil {
		log.Fatal(err)
	}
	go (&pretend.Mail{Got: func(m string) { fmt.Println(m) }}).Serve(l)
	log.Fatal(http.ListenAndServe("127.0.0.1:4030", &pretend.Google{URL: "http://127.0.0.1:4030", ID: "demo", Secret: "demo"}))
}
