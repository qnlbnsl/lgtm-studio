// Command product is the stand-in product of the paired checks of sprint G of stage 2, part 9. A
// preview runs it with the port in PORT, as a product's development server would run.
//
// It serves a page that loads its script and its style by absolute paths, echoes the cookies that
// reach it, and can set the website's session cookie, so that a check sees what a frame passes. It
// records its process, its child's process, its group and its folder in a file, and every Cookie
// header that reached it in another, so that a check sees that a stop ends the whole group and
// that no session cookie ever arrived.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"syscall"
	"time"
)

// Page is the product's page. Its script and its style are loaded by absolute paths.
const Page = `<!doctype html>
<html>
<head>
<title>Stand-in product</title>
<link rel="stylesheet" href="/static/style.css">
</head>
<body>
<h1 id="product">The stand-in product</h1>
<script src="/static/app.js"></script>
</body>
</html>
`

// Script and Style are the product's assets.
const (
	Script = "document.getElementById('product').dataset.loaded = 'yes';\n"
	Style  = "#product { color: rebeccapurple; }\n"
)

// FailureLine is what the product prints before it exits with -fail.
const FailureLine = "The stand-in product could not open its database."

// Processes is the content of the file processes.json in the record folder.
type Processes struct {
	PID    int    `json:"pid"`
	Child  int    `json:"child"`
	Group  int    `json:"group"`
	Folder string `json:"folder"`
	Port   string `json:"port"`
}

func main() {
	record := flag.String("record", "", "the folder of the product's records")
	delay := flag.Duration("delay", 0, "how long the product waits before it listens")
	fail := flag.Bool("fail", false, "print a failure and exit with status 3")
	child := flag.Bool("child", false, "sleep until a signal, as the product's child")
	flag.Parse()

	if *child {
		time.Sleep(time.Hour)
		return
	}
	if *fail {
		fmt.Println("The stand-in product starts.")
		fmt.Fprintln(os.Stderr, FailureLine)
		os.Exit(3)
	}
	port := os.Getenv("PORT")
	if port == "" || *record == "" {
		fmt.Fprintln(os.Stderr, "The stand-in product needs PORT and -record.")
		os.Exit(2)
	}

	// The child stays in the product's process group, as a development server's workers do.
	self, err := os.Executable()
	if err != nil {
		fmt.Fprintln(os.Stderr, "The stand-in product cannot find itself.")
		os.Exit(2)
	}
	sleeper := exec.Command(self, "-child")
	if err := sleeper.Start(); err != nil {
		fmt.Fprintln(os.Stderr, "The stand-in product cannot start its child.")
		os.Exit(2)
	}
	folder, _ := os.Getwd()
	group, _ := syscall.Getpgid(os.Getpid())
	processes, _ := json.Marshal(Processes{PID: os.Getpid(), Child: sleeper.Process.Pid, Group: group, Folder: folder, Port: port})
	if err := os.WriteFile(filepath.Join(*record, "processes.json"), processes, 0o600); err != nil {
		fmt.Fprintln(os.Stderr, "The stand-in product cannot write its record.")
		os.Exit(2)
	}

	cookies, err := os.OpenFile(filepath.Join(*record, "cookies.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		fmt.Fprintln(os.Stderr, "The stand-in product cannot write its cookie log.")
		os.Exit(2)
	}
	var cookiesMu sync.Mutex
	logCookies := func(r *http.Request) {
		cookiesMu.Lock()
		defer cookiesMu.Unlock()
		for _, line := range r.Header.Values("Cookie") {
			_, _ = fmt.Fprintln(cookies, line)
		}
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(Page))
	})
	mux.HandleFunc("GET /static/app.js", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		_, _ = w.Write([]byte(Script))
	})
	mux.HandleFunc("GET /static/style.css", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/css; charset=utf-8")
		_, _ = w.Write([]byte(Style))
	})
	// The cookies that reached the product, as one line.
	mux.HandleFunc("GET /cookies", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte(r.Header.Get("Cookie")))
	})
	// A page that tries to set the website's session cookie.
	mux.HandleFunc("GET /plant", func(w http.ResponseWriter, _ *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "lgtm_session", Value: "planted-by-the-product", Path: "/"})
		_, _ = w.Write([]byte("The product planted a cookie.\n"))
	})
	// A socket that would switch protocols, if a frame passed the upgrade on.
	mux.HandleFunc("GET /socket", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Connection", "Upgrade")
		w.Header().Set("Upgrade", "websocket")
		w.WriteHeader(http.StatusSwitchingProtocols)
	})

	time.Sleep(*delay)
	listener, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", port))
	if err != nil {
		fmt.Fprintln(os.Stderr, "The stand-in product cannot listen on its port.")
		os.Exit(2)
	}
	fmt.Println("The stand-in product listens.")
	server := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			logCookies(r)
			mux.ServeHTTP(w, r)
		}),
		ReadHeaderTimeout: 10 * time.Second,
	}
	_ = server.Serve(listener)
}
