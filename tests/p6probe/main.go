// Disposable test network only. Build statically and import into containerd.
package main

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"time"
)

func must(e error) {
	if e != nil {
		panic(e)
	}
}
func forward(client net.Conn) {
	defer client.Close()
	for _, addr := range os.Args[2:] {
		backend, e := net.DialTimeout("tcp", addr, 500*time.Millisecond)
		if e != nil {
			continue
		}
		defer backend.Close()
		go func() { io.Copy(backend, client); backend.Close() }()
		io.Copy(client, backend)
		return
	}
}
func main() {
	switch os.Args[1] {
	case "lb":
		l, e := net.Listen("tcp", ":6443")
		must(e)
		for {
			client, e := l.Accept()
			must(e)
			go forward(client)
		}
	case "get":
		for _, host := range os.Args[2:] {
			ips, e := net.LookupHost(host)
			must(e)
			r, e := (&http.Client{Timeout: 4 * time.Second}).Get("http://" + host + ":8080/")
			must(e)
			data, e := io.ReadAll(r.Body)
			r.Body.Close()
			must(e)
			if string(data) != "ed-p6-proof" {
				panic("unexpected data")
			}
			fmt.Println(host, ips, string(data))
		}
	case "client":
		time.Sleep(24 * time.Hour)
	case "seed", "read":
		if os.Args[1] == "seed" {
			must(os.WriteFile("/data/proof", []byte("ed-p6-proof"), 0600))
		}
		data, e := os.ReadFile("/data/proof")
		must(e)
		http.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) { w.Write(data) })
		must(http.ListenAndServe(":8080", nil))
	default:
		panic("unknown probe")
	}
}
