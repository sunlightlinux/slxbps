// fileserver serves a directory over HTTP on a loopback port, for the
// cases that need a remote repository. It prints nothing and runs
// until killed.
//
//	fileserver DIR PORT
package main

import (
	"net/http"
	"os"
)

func main() {
	if len(os.Args) != 3 {
		os.Exit(2)
	}
	files := http.FileServer(http.Dir(os.Args[1]))
	// With the type given the server does not send the first 512
	// bytes of a file apart from the rest, to guess it.
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/octet-stream")
		files.ServeHTTP(w, r)
	})
	if err := http.ListenAndServe("127.0.0.1:"+os.Args[2], h); err != nil {
		os.Exit(1)
	}
}
