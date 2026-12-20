// Package web はキューのブラウザ画面を 127.0.0.1 で出す
package web

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/inari111/hcq/internal/deliver"
	"github.com/inari111/hcq/internal/overview"
	"github.com/inari111/hcq/internal/queue"
)

//go:embed static
var staticFS embed.FS

type Server struct {
	svc   *deliver.Service
	src   *overview.Source // 進行中の依頼とプランの出どころ。nil なら出さない
	token string
	port  int
	org   string // 最初に選ぶ org。空なら all
	mux   *http.ServeMux
}

// New は乱数のトークンを作ってサーバーを用意する。port は Listen 後に決まった値を渡す。
// org は画面を開いたときに選ぶ org（空なら全 org をまとめた all）
func New(svc *deliver.Service, port int, org string) (*Server, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return nil, err
	}
	s := &Server{svc: svc, token: hex.EncodeToString(b), port: port, org: org, mux: http.NewServeMux()}
	s.routes()
	return s, nil
}

// WithSource は進行中の依頼とプランの出どころを持たせる
func (s *Server) WithSource(src *overview.Source) *Server {
	s.src = src
	return s
}

func (s *Server) Token() string { return s.token }

// Port は待ち受けているポート
func (s *Server) Port() int { return s.port }

func (s *Server) URL() string {
	u := "http://127.0.0.1:" + strconv.Itoa(s.port) + "/?token=" + s.token
	if s.org != "" {
		u += "&org=" + url.QueryEscape(s.org)
	}
	return u
}

func (s *Server) routes() {
	// static と static/index.html は go:embed で埋め込んであるので、Sub と ReadFile は失敗しない
	sub, _ := fs.Sub(staticFS, "static")
	files := http.FileServer(http.FS(sub))
	s.mux.Handle("GET /app.js", files)
	s.mux.Handle("GET /app.css", files)
	s.mux.HandleFunc("GET /{$}", s.auth(func(w http.ResponseWriter, r *http.Request) {
		b, _ := staticFS.ReadFile("static/index.html")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(b)
	}))
	// 一覧は ?org= で絞る（空なら全 org）。項目は id がキューの中でしか一意でないので (org, id) で指す
	s.mux.HandleFunc("GET /api/items", s.auth(s.listItems))
	s.mux.HandleFunc("GET /api/orgs/{org}/items/{id}", s.auth(s.getItem))
	s.mux.HandleFunc("GET /api/orgs/{org}/items/{id}/evidence/{name}", s.auth(s.evidence))
	s.mux.HandleFunc("POST /api/orgs/{org}/items/{id}/answer", s.auth(s.answer))
	s.mux.HandleFunc("POST /api/orgs/{org}/items/{id}/reply", s.auth(s.reply))
	s.mux.HandleFunc("POST /api/orgs/{org}/items/{id}/snooze", s.auth(s.snooze))
	s.mux.HandleFunc("POST /api/orgs/{org}/items/{id}/brain", s.auth(s.brain))
	s.mux.HandleFunc("POST /api/orgs/{org}/items/{id}/redeliver", s.auth(s.redeliver))
	s.progressRoutes()
	s.boardRoutes()
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// 別の名前で 127.0.0.1 を指す DNS からのアクセスを断る
	if !s.allowedHost(r.Host) {
		http.Error(w, "forbidden host", http.StatusForbidden)
		return
	}
	h := w.Header()
	h.Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self'; media-src 'self'; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Cache-Control", "no-store")
	s.mux.ServeHTTP(w, r)
}

func (s *Server) allowedHost(host string) bool {
	p := strconv.Itoa(s.port)
	return host == "127.0.0.1:"+p || host == "localhost:"+p
}

// auth はトークンを確かめる。POST は Origin も確かめる
func (s *Server) auth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		tok := r.Header.Get("X-Hcq-Token")
		if tok == "" {
			tok = r.URL.Query().Get("token")
		}
		if subtle.ConstantTimeCompare([]byte(tok), []byte(s.token)) != 1 {
			http.Error(w, "token が違う。hcq serve が表示した URL から開く", http.StatusForbidden)
			return
		}
		if r.Method != http.MethodGet {
			origin := r.Header.Get("Origin")
			p := strconv.Itoa(s.port)
			if origin != "http://127.0.0.1:"+p && origin != "http://localhost:"+p {
				http.Error(w, "forbidden origin", http.StatusForbidden)
				return
			}
		}
		next(w, r)
	}
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, err error) {
	code := http.StatusBadRequest
	switch {
	case errors.Is(err, queue.ErrNotFound), errors.Is(err, queue.ErrNoQueue):
		code = http.StatusNotFound
	case errors.Is(err, queue.ErrAlreadyAnswered), errors.Is(err, queue.ErrChanged):
		code = http.StatusConflict
	}
	if c := progressErrCode(err); c != 0 {
		code = c
	}
	writeJSON(w, code, map[string]string{"error": err.Error()})
}

func (s *Server) listItems(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	org := s.svc.Queues.Canonical(q.Get("org"))
	items, err := s.svc.Queues.List(org, queue.Filter{All: q.Get("all") == "1", Stuck: true})
	if err != nil {
		writeErr(w, err)
		return
	}
	orgs, err := s.svc.Queues.Orgs()
	if err != nil {
		writeErr(w, err)
		return
	}
	if items == nil {
		items = []queue.Item{}
	}
	if orgs == nil {
		orgs = []string{}
	}
	// queue_orgs はキューがある org。org の一覧には requests だけの org も載る
	queueOrgs, err := s.svc.Queues.QueueOrgs()
	if err != nil {
		writeErr(w, err)
		return
	}
	if queueOrgs == nil {
		queueOrgs = []string{}
	}
	// wait_stopped は、Rex で動く org のうち、待ち受け（hcq wait）が動いていないもの
	stopped := s.svc.Queues.WaitStopped(org)
	if stopped == nil {
		stopped = []string{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "orgs": orgs, "queue_orgs": queueOrgs, "wait_stopped": stopped, "now": time.Now()})
}

// item は URL の (org, id) の項目とキューを返す
func (s *Server) item(r *http.Request) (*queue.Store, queue.Item, string, error) {
	st, err := s.svc.Queues.Store(r.PathValue("org"))
	if err != nil {
		return nil, queue.Item{}, "", err
	}
	it, body, err := st.Get(r.PathValue("id"))
	return st, it, body, err
}

type itemView struct {
	queue.Item
	Body           string   `json:"body"`
	Actions        []string `json:"actions"`
	PrimaryAction  string   `json:"primary_action"`
	NegativeAction string   `json:"negative_action"`
}

func (s *Server) view(it queue.Item, body string) itemView {
	return itemView{Item: it, Body: body, Actions: queue.Actions(it.Type),
		PrimaryAction: queue.PrimaryAction(it.Type), NegativeAction: queue.NegativeAction(it.Type)}
}

func (s *Server) getItem(w http.ResponseWriter, r *http.Request) {
	_, it, body, err := s.item(r)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s.view(it, body))
}

func (s *Server) evidence(w http.ResponseWriter, r *http.Request) {
	st, it, _, err := s.item(r)
	if err != nil {
		writeErr(w, err)
		return
	}
	p, err := st.EvidencePath(it, r.PathValue("name"))
	if err != nil {
		writeErr(w, err)
		return
	}
	// 証跡の HTML（plan.html など）は別の文脈で開かれるので、スクリプトを動かさない
	w.Header().Set("Content-Security-Policy", "default-src 'none'; img-src 'self' data:; media-src 'self'; style-src 'unsafe-inline'; sandbox")
	http.ServeFile(w, r, p)
}

func decode(r *http.Request, v any) error {
	r.Body = http.MaxBytesReader(nil, r.Body, 1<<20)
	return json.NewDecoder(r.Body).Decode(v)
}

func (s *Server) answer(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Action  string `json:"action"`
		Choice  string `json:"choice"`
		Comment string `json:"comment"`
		Seen    *int   `json:"seen"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	it, err := s.svc.Answer(r.Context(), r.PathValue("org"), r.PathValue("id"), queue.Answer{Action: in.Action, Choice: in.Choice, Comment: in.Comment, Via: "web", Seen: in.Seen})
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, it)
}

// reply はコメントを AI に返す。項目は open のまま
func (s *Server) reply(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Comment string `json:"comment"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	it, err := s.svc.Reply(r.Context(), r.PathValue("org"), r.PathValue("id"), in.Comment, "web")
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, it)
}

func (s *Server) snooze(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Minutes int `json:"minutes"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	if in.Minutes <= 0 {
		in.Minutes = 60
	}
	st, err := s.svc.Queues.Store(r.PathValue("org"))
	if err != nil {
		writeErr(w, err)
		return
	}
	it, err := st.Snooze(r.PathValue("id"), time.Now().Add(time.Duration(in.Minutes)*time.Minute))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, it)
}

func (s *Server) brain(w http.ResponseWriter, r *http.Request) {
	st, err := s.svc.Queues.Store(r.PathValue("org"))
	if err != nil {
		writeErr(w, err)
		return
	}
	it, err := st.ToggleBrain(r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, it)
}

func (s *Server) redeliver(w http.ResponseWriter, r *http.Request) {
	it, err := s.svc.Redeliver(r.Context(), r.PathValue("org"), r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, it)
}

// ErrShutdownTimeout は、止める期限までに配達の結果を書き終えられなかったことを表す
var ErrShutdownTimeout = errors.New("web: 期限までに止められなかった")

// ListenAndServe は 127.0.0.1 の空いているポート（port が 0 のとき）で待ち受ける
func ListenAndServe(ctx context.Context, svc *deliver.Service, src *overview.Source, port int, org string, ready func(*Server)) error {
	ln, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		return err
	}
	s, err := New(svc, ln.Addr().(*net.TCPAddr).Port, org)
	if err != nil {
		ln.Close()
		return err
	}
	s.WithSource(src)
	srv := &http.Server{Handler: s, ReadHeaderTimeout: 10 * time.Second}
	stopped := make(chan error, 1)
	go func() {
		defer close(stopped)
		<-ctx.Done()
		// 送っている途中の配達があれば、結果を書き終えるまで待つ。先に戻るとプロセスが終わり、pending のまま残る
		sctx, cancel := context.WithTimeout(context.Background(), queue.SendTimeout+5*time.Second)
		defer cancel()
		if err := srv.Shutdown(sctx); errors.Is(err, context.DeadlineExceeded) {
			stopped <- fmt.Errorf("%w: %v", ErrShutdownTimeout, err)
		}
	}()
	if ready != nil {
		ready(s)
	}
	if err := srv.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	// Serve は Shutdown を呼んだ時点で戻るので、Shutdown が終わるのを待つ
	return <-stopped
}
