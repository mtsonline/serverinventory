// Command fakessh plays two hosts for the browser tests, on 127.0.0.1:8093
// and 127.0.0.2:8093. Every key of the user "inventar" is accepted; nothing
// is ever executed. POST /key and /kernel on 127.0.0.1:8094 give the first
// one another host key or kernel.
package main

import (
	"log"
	"net"
	"net/http"

	"github.com/mtsonline/serverinventory/internal/sshtest"
)

func main() {
	hosts := []*sshtest.Host{}
	for _, x := range [][2]string{{"127.0.0.1:8093", "web1"}, {"127.0.0.2:8093", "web2"}} {
		h := &sshtest.Host{AnyKey: "inventar", Commands: sshtest.Debian(x[1])}
		if x[1] == "web2" {
			h.Sudo = "no"
		}
		h.Forward = func(address string) (net.Conn, error) { return net.Dial("tcp", address) }
		if err := h.Listen(x[0]); err != nil {
			log.Fatal(err)
		}
		hosts = append(hosts, h)
	}
	http.HandleFunc("POST /key", func(http.ResponseWriter, *http.Request) {
		hosts[0].Lock()
		defer hosts[0].Unlock()
		hosts[0].Key = sshtest.NewKey()
	})
	http.HandleFunc("POST /kernel", func(http.ResponseWriter, *http.Request) {
		hosts[0].Lock()
		defer hosts[0].Unlock()
		hosts[0].Commands["uname -snrm"] = sshtest.Answer{Out: "Linux web1 6.13.1 x86_64\n"}
	})
	log.Fatal(http.ListenAndServe("127.0.0.1:8094", nil)) // #nosec G114 -- only for the browser tests
}
