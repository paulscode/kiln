package frontdoor

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"text/template"
	"time"

	"github.com/paulscode/kiln/daemon/internal/addresses"
	"github.com/paulscode/kiln/daemon/internal/clients"
	"github.com/paulscode/kiln/daemon/internal/config"
	"github.com/paulscode/kiln/daemon/internal/netaddr"
	"github.com/paulscode/kiln/daemon/internal/pki"
)

// enroller serves the build port's HTTP/1.1 side: the one-time enrollment endpoints.
// They are reachable without a client certificate, so everything here is keyed on the
// enrollment code and rate-limited per remote address.
type enroller struct {
	ca       *pki.Authority
	clients  *clients.Registry
	book     *addresses.Book
	nodeName func() string
	platform string
	log      *slog.Logger

	mu    sync.Mutex
	fails map[string]*failWindow
}

type failWindow struct {
	start time.Time
	n     int
}

const (
	failLimit  = 10
	failPeriod = 10 * time.Minute
)

func newEnroller(ca *pki.Authority, cl *clients.Registry, book *addresses.Book, nodeName func() string, platform string, log *slog.Logger) *enroller {
	return &enroller{ca: ca, clients: cl, book: book, nodeName: nodeName, platform: platform, log: log, fails: map[string]*failWindow{}}
}

func (e *enroller) blocked(ip string) bool {
	ip = netaddr.Key(ip)
	e.mu.Lock()
	defer e.mu.Unlock()
	w := e.fails[ip]
	if w == nil {
		return false
	}
	if time.Since(w.start) > failPeriod {
		delete(e.fails, ip)
		return false
	}
	return w.n >= failLimit
}

func (e *enroller) fail(ip string) {
	ip = netaddr.Key(ip)
	e.mu.Lock()
	defer e.mu.Unlock()
	for k, w := range e.fails {
		if time.Since(w.start) > failPeriod {
			delete(e.fails, k)
		}
	}
	w := e.fails[ip]
	if w == nil && len(e.fails) >= 4096 {
		// Bounded: drop the oldest window, never one that is currently blocking.
		var oldest string
		var at time.Time
		for k, fw := range e.fails {
			if fw.n < failLimit && (oldest == "" || fw.start.Before(at)) {
				oldest, at = k, fw.start
			}
		}
		if oldest == "" {
			return
		}
		delete(e.fails, oldest)
	}
	if w == nil {
		w = &failWindow{start: time.Now()}
		e.fails[ip] = w
	}
	w.n++
}

func (e *enroller) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /enroll/{code}", e.script)
	mux.HandleFunc("POST /enroll/{code}", e.sign)
	mux.HandleFunc("GET /ca.pem", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/x-pem-file")
		_, _ = w.Write(e.ca.CAPEM())
	})
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		fmt.Fprintln(w, "This is a Kiln build port. It serves docker buildx over mutual TLS.")
		fmt.Fprintln(w, "To connect a workstation, open the Kiln dashboard from your StartOS server and add a client.")
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		mux.ServeHTTP(w, r)
	})
}

var (
	nameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,62}$`)
	hostRe = regexp.MustCompile(`^[A-Za-z0-9.:-]{1,253}$`)
)

// NodeSlug turns a display name into something usable as a buildx node name.
func NodeSlug(name, platform string) string {
	var b strings.Builder
	for _, c := range strings.ToLower(name) {
		switch {
		case (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9'):
			b.WriteRune(c)
		case c == '-' || c == '_' || c == '.' || c == ' ':
			b.WriteByte('-')
		}
	}
	slug := strings.Trim(b.String(), "-")
	if slug == "" {
		slug = "kiln"
	}
	arch := platform
	if i := strings.LastIndex(platform, "/"); i >= 0 {
		arch = platform[i+1:]
	}
	if !strings.HasSuffix(slug, "-"+arch) {
		slug += "-" + arch
	}
	if len(slug) > 63 {
		slug = slug[:63]
	}
	return slug
}

type scriptData struct {
	Client     string
	Host       string
	Port       int
	Pin        string
	Code       string
	Builder    string
	Node       string
	Platform   string
	ServerName string
	Mode       string
	Local      string
}

// shellError is served (with status 200) when the script cannot be generated, so that
// `curl … | sh` prints the reason instead of silently doing nothing.
func shellError(w http.ResponseWriter, msg string) {
	w.Header().Set("Content-Type", "text/x-shellscript; charset=utf-8")
	fmt.Fprintf(w, "#!/bin/sh\nprintf '%%s\\n' 'kiln: %s' >&2\nexit 1\n", strings.ReplaceAll(msg, "'", ""))
}

func (e *enroller) script(w http.ResponseWriter, r *http.Request) {
	ip := remoteIP(remoteAddr(r))
	if e.blocked(ip) {
		shellError(w, "too many failed attempts from this address. Wait ten minutes and try again.")
		return
	}
	code := r.PathValue("code")
	name, ok := e.clients.Peek(code)
	if !ok {
		e.fail(ip)
		shellError(w, "this enrollment code is not valid or has expired. Create a new one in the Kiln dashboard.")
		return
	}
	q := r.URL.Query()
	d := scriptData{
		Client:     sanitizeComment(name),
		Pin:        e.ca.Info().Pin,
		Code:       clients.NormalizeCode(code),
		Builder:    "kiln",
		Node:       NodeSlug(e.nodeName(), e.platform),
		Platform:   e.platform,
		ServerName: config.ServerName,
		Mode:       "auto",
		Local:      "0",
	}
	// The address the workstation used to get here is the one that works for it.
	host, portStr, err := net.SplitHostPort(r.Host)
	if err != nil {
		host, portStr = r.Host, ""
	}
	d.Host = strings.Trim(host, "[]")
	d.Port, _ = strconv.Atoi(portStr)
	if v := q.Get("host"); v != "" {
		d.Host = strings.Trim(v, "[]")
	}
	if v := q.Get("port"); v != "" {
		d.Port, _ = strconv.Atoi(v)
	}
	if v := q.Get("builder"); v != "" {
		d.Builder = v
	}
	if v := q.Get("node"); v != "" {
		d.Node = v
	}
	if v := q.Get("mode"); v != "" {
		d.Mode = v
	}
	if q.Get("local") == "1" {
		d.Local = "1"
	}
	// Every value below is written into a shell script: accept only what cannot break out
	// of a single-quoted string.
	switch {
	case !hostRe.MatchString(d.Host):
		shellError(w, "the host in the enrollment address is not valid.")
		return
	case d.Port < 1 || d.Port > 65535:
		shellError(w, "the port in the enrollment address is not valid.")
		return
	case !nameRe.MatchString(d.Builder):
		shellError(w, "the builder name may only contain letters, digits, dots, dashes and underscores.")
		return
	case !nameRe.MatchString(d.Node):
		shellError(w, "the node name may only contain letters, digits, dots, dashes and underscores.")
		return
	case d.Mode != "auto" && d.Mode != "create" && d.Mode != "append":
		shellError(w, "mode must be auto, create or append.")
		return
	}
	w.Header().Set("Content-Type", "text/x-shellscript; charset=utf-8")
	if err := scriptTmpl.Execute(w, d); err != nil {
		e.log.Warn("writing the enrollment script failed", "error", err)
	}
}

func sanitizeComment(s string) string {
	var b strings.Builder
	for _, c := range s {
		if c >= 0x20 && c != 0x7f && c != '\'' && c != '"' && c != '`' && c != '$' && c != '\\' {
			b.WriteRune(c)
		}
	}
	return b.String()
}

func remoteAddr(r *http.Request) net.Addr {
	host, port, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return &net.TCPAddr{}
	}
	p, _ := strconv.Atoi(port)
	return &net.TCPAddr{IP: net.ParseIP(host), Port: p}
}

func (e *enroller) sign(w http.ResponseWriter, r *http.Request) {
	ip := remoteIP(remoteAddr(r))
	if e.blocked(ip) {
		http.Error(w, "too many failed attempts; wait ten minutes", http.StatusTooManyRequests)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 32<<10))
	if err != nil {
		http.Error(w, "the certificate request is too large", http.StatusRequestEntityTooLarge)
		return
	}
	res, err := e.clients.Enroll(r.PathValue("code"), body, ip)
	if err != nil {
		if errors.Is(err, clients.ErrBadCode) {
			e.fail(ip)
			http.Error(w, err.Error(), http.StatusForbidden)
			return
		}
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if strings.Contains(r.Header.Get("Accept"), "application/json") {
		w.Header().Set("Content-Type", "application/json")
		out := map[string]any{
			"certPem":    string(res.CertPEM),
			"caPem":      string(res.CAPEM),
			"clientId":   res.Client.ID,
			"name":       res.Client.Name,
			"serverName": config.ServerName,
		}
		if res.Client.ExpiresAt != nil {
			out["expiresAt"] = res.Client.ExpiresAt
		}
		_ = json.NewEncoder(w).Encode(out)
		return
	}
	// Default: the client certificate followed by the CA certificate, for the shell script.
	w.Header().Set("Content-Type", "application/x-pem-file")
	_, _ = w.Write(res.CertPEM)
	_, _ = w.Write(res.CAPEM)
}

var scriptTmpl = template.Must(template.New("enroll").Parse(`#!/bin/sh
# Kiln enrollment for the workstation "{{.Client}}".
# Served for one-time use by the Kiln node at {{.Host}}.
#
# What this does:
#   1. creates a private key for this workstation (it never leaves this machine),
#   2. asks the Kiln node to sign a certificate for it, using your one-time code,
#   3. adds the node to a docker buildx builder, so builds for {{.Platform}} run on it.
#
# Files are written under ~/.kiln/{{.Node}}/ (override the base with KILN_HOME).
set -eu

KILN_HOST='{{.Host}}'
KILN_PORT='{{.Port}}'
KILN_PIN='{{.Pin}}'
KILN_CODE='{{.Code}}'
KILN_BUILDER='{{.Builder}}'
KILN_NODE='{{.Node}}'
KILN_PLATFORM='{{.Platform}}'
KILN_SERVERNAME='{{.ServerName}}'
KILN_MODE='{{.Mode}}'
KILN_LOCAL='{{.Local}}'

say() { printf 'kiln: %s\n' "$*"; }
die() { printf 'kiln: %s\n' "$*" >&2; exit 1; }
need() { command -v "$1" >/dev/null 2>&1 || die "'$1' is required but was not found"; }

need docker
need openssl
need curl
need awk
docker buildx version >/dev/null 2>&1 || die "docker buildx is required (https://docs.docker.com/go/buildx/)"

case "$KILN_HOST" in
  *:*) HOSTPORT="[$KILN_HOST]:$KILN_PORT" ;;
  *) HOSTPORT="$KILN_HOST:$KILN_PORT" ;;
esac

DIR="${KILN_HOME:-$HOME/.kiln}/$KILN_NODE"
umask 077
mkdir -p "$DIR"
TMP="$DIR/.enroll.$$"
mkdir "$TMP"
trap 'rm -rf "$TMP"' EXIT
trap 'exit 1' INT TERM

exists=0
docker buildx inspect "$KILN_BUILDER" >/dev/null 2>&1 && exists=1
if [ "$exists" = 1 ]; then
  [ "$KILN_MODE" = create ] && die "a builder named '$KILN_BUILDER' already exists. Remove it (docker buildx rm $KILN_BUILDER) or add this node to it instead."
  driver=$(docker buildx inspect "$KILN_BUILDER" 2>/dev/null | awk '/^Driver:/ { print $2; exit }')
  [ "$driver" = remote ] || die "the builder '$KILN_BUILDER' uses the '$driver' driver. Kiln nodes need a 'remote' builder: choose another builder name in the dashboard, or remove it with: docker buildx rm $KILN_BUILDER"
else
  [ "$KILN_MODE" = append ] && die "there is no builder named '$KILN_BUILDER' on this workstation to add the node to."
fi

say "creating a private key in $DIR"
openssl ecparam -name prime256v1 -genkey -noout -out "$TMP/key.pem" 2>/dev/null || die "openssl could not create a key"
openssl req -new -key "$TMP/key.pem" -subj "/CN=kiln-client" -out "$TMP/request.csr" 2>/dev/null || die "openssl could not create a certificate request"

say "asking $HOSTPORT to sign it"
curl -fsSk --pinnedpubkey "$KILN_PIN" -X POST -H 'Content-Type: application/x-pem-file' \
  --data-binary "@$TMP/request.csr" -o "$TMP/chain.pem" "https://$HOSTPORT/enroll/$KILN_CODE" \
  || die "enrollment was refused. The code may have expired or already been used: create a new one in the Kiln dashboard."

awk -v cert="$TMP/cert.pem" -v ca="$TMP/ca.pem" \
  '/-----BEGIN CERTIFICATE-----/ { n++ } n == 1 { print > cert } n == 2 { print > ca }' "$TMP/chain.pem"
[ -s "$TMP/cert.pem" ] && [ -s "$TMP/ca.pem" ] || die "the node's reply was not understood"
mv "$TMP/key.pem" "$DIR/key.pem"
mv "$TMP/cert.pem" "$DIR/cert.pem"
mv "$TMP/ca.pem" "$DIR/ca.pem"

OPTS="cacert=$DIR/ca.pem,cert=$DIR/cert.pem,key=$DIR/key.pem,servername=$KILN_SERVERNAME"
if [ "$exists" = 1 ]; then
  say "adding node '$KILN_NODE' to the builder '$KILN_BUILDER'"
  docker buildx create --append --name "$KILN_BUILDER" --node "$KILN_NODE" --driver remote \
    --platform "$KILN_PLATFORM" --driver-opt "$OPTS" "tcp://$HOSTPORT" >/dev/null
else
  say "creating the builder '$KILN_BUILDER' with node '$KILN_NODE'"
  docker buildx create --name "$KILN_BUILDER" --node "$KILN_NODE" --driver remote \
    --platform "$KILN_PLATFORM" --driver-opt "$OPTS" "tcp://$HOSTPORT" >/dev/null
fi

if [ "$KILN_LOCAL" = 1 ]; then
  LOCAL_PLATFORM=$(docker version --format '{{"{{"}}.Server.Os{{"}}"}}/{{"{{"}}.Server.Arch{{"}}"}}' 2>/dev/null || true)
  if [ -z "$LOCAL_PLATFORM" ]; then
    say "could not detect this machine's platform; not adding it as a node"
  elif [ "$LOCAL_PLATFORM" = "$KILN_PLATFORM" ]; then
    say "this workstation is also $KILN_PLATFORM; not adding it as a second node"
  else
    # A remote builder cannot mix in a docker-container node directly, so this workstation
    # joins through its own BuildKit container.
    docker buildx inspect kiln-local >/dev/null 2>&1 || docker buildx create --name kiln-local --driver docker-container >/dev/null
    docker buildx inspect kiln-local --bootstrap >/dev/null 2>&1 || die "could not start this workstation's BuildKit container"
    docker buildx create --append --name "$KILN_BUILDER" --node local --driver remote \
      --platform "$LOCAL_PLATFORM" "docker-container://buildx_buildkit_kiln-local0" >/dev/null
    say "added this workstation as node 'local' for $LOCAL_PLATFORM"
  fi
fi

if docker buildx inspect "$KILN_BUILDER" --bootstrap >/dev/null 2>&1; then
  say "connected. '$KILN_BUILDER' now builds $KILN_PLATFORM natively on $KILN_NODE."
else
  say "the builder was set up, but a test connection failed. Check: docker buildx inspect $KILN_BUILDER"
fi
printf '\n  Use it for one build:    docker buildx build --builder %s --platform %s .\n' "$KILN_BUILDER" "$KILN_PLATFORM"
printf '  With StartOS packaging:  BUILDX_BUILDER=%s start-cli s9pk pack\n' "$KILN_BUILDER"
printf '  Make it the default:     docker buildx use %s\n\n' "$KILN_BUILDER"
`))
