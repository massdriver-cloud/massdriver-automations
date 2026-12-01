package automation

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

// SignatureTolerance is how far a webhook timestamp may be from now. It limits replay of a captured request.
const SignatureTolerance = 5 * time.Minute

// DefaultSigningSecretEnv is the environment variable that holds the signing secret of the automation name's event
// destination when its config sets no signing_secret_env: MASSDRIVER_SIGNING_SECRET_ and the name in upper case,
// with underscores for dashes, such as MASSDRIVER_SIGNING_SECRET_STASH_SYNC.
func DefaultSigningSecretEnv(name string) string {
	return "MASSDRIVER_SIGNING_SECRET_" + strings.ToUpper(strings.ReplaceAll(name, "-", "_"))
}

// SharedSigningSecretEnv holds one signing secret for every automation that has no secret of its own. It trades
// safety for ease: whoever holds it can sign events for every automation.
const SharedSigningSecretEnv = "MASSDRIVER_SIGNING_SECRET"

// SigningSecretFor returns the signing secret of the automation name. configured is its config's signing_secret_env,
// or "". A configured variable must be set. Otherwise the automation's default variable wins over the shared one.
func SigningSecretFor(name, configured string) ([]byte, error) {
	if configured != "" {
		return SigningSecretFromEnv(configured)
	}
	env := DefaultSigningSecretEnv(name)
	switch {
	case os.Getenv(env) != "":
		return SigningSecretFromEnv(env)
	case os.Getenv(SharedSigningSecretEnv) != "":
		return SigningSecretFromEnv(SharedSigningSecretEnv)
	default:
		return nil, fmt.Errorf("missing required env vars: [%s or %s]", env, SharedSigningSecretEnv)
	}
}

// signingSecretEnvs are the variables that SigningSecretFromEnv read, besides the default names.
var signingSecretEnvs sync.Map

// IsSigningSecretEnv reports whether the environment variable name holds a signing secret: a default name, or one
// that SigningSecretFromEnv read. Code that hands the environment to a config's commands leaves these out.
func IsSigningSecretEnv(name string) bool {
	if strings.HasPrefix(name, "MASSDRIVER_SIGNING_SECRET") {
		return true
	}
	_, ok := signingSecretEnvs.Load(name)
	return ok
}

// SigningSecretFromEnv decodes the `whsec_` secret in the environment variable env.
func SigningSecretFromEnv(env string) ([]byte, error) {
	signingSecretEnvs.Store(env, true)
	s := os.Getenv(env)
	if s == "" {
		return nil, fmt.Errorf("missing required env vars: [%s]", env)
	}
	return DecodeSigningSecret(env, s)
}

// DecodeSigningSecret decodes a `whsec_` signing secret. env names where it came from, for the error.
func DecodeSigningSecret(env, s string) ([]byte, error) {
	b, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(s, "whsec_"))
	if err != nil || s == "" {
		return nil, fmt.Errorf("%s is not a whsec_ secret", env)
	}
	return b, nil
}

// Reasons that VerifySignature rejects a request. Each error's text is the reason.
var (
	ErrMissingHeaders      = signatureError("missing_headers")
	ErrBadTimestamp        = signatureError("bad_timestamp")
	ErrTimestampOutOfRange = signatureError("timestamp_out_of_range")
	ErrSignatureMismatch   = signatureError("signature_mismatch")
)

type signatureError string

func (e signatureError) Error() string { return string(e) }

// Verify checks a Standard Webhooks signature: base64 HMAC-SHA256 of "<id>.<timestamp>.<body>".
func Verify(secret []byte, h http.Header, body []byte, now time.Time) bool {
	return VerifySignature(secret, h, body, now) == nil
}

// VerifySignature is Verify that returns why it rejects the request: ErrMissingHeaders, ErrBadTimestamp,
// ErrTimestampOutOfRange, or ErrSignatureMismatch.
func VerifySignature(secret []byte, h http.Header, body []byte, now time.Time) error {
	id, ts, sigs := h.Get("webhook-id"), h.Get("webhook-timestamp"), h.Get("webhook-signature")
	if id == "" || ts == "" || sigs == "" {
		return ErrMissingHeaders
	}
	sec, err := strconv.ParseInt(ts, 10, 64)
	if err != nil {
		return ErrBadTimestamp
	}
	if d := now.Sub(time.Unix(sec, 0)); d > SignatureTolerance || d < -SignatureTolerance {
		return ErrTimestampOutOfRange
	}

	expected := Sign(secret, id, ts, body)
	for _, sig := range strings.Fields(sigs) {
		if v, ok := strings.CutPrefix(sig, "v1,"); ok && hmac.Equal([]byte(v), []byte(expected)) {
			return nil
		}
	}
	return ErrSignatureMismatch
}

// Sign returns the base64 signature that Massdriver sends after "v1,".
func Sign(secret []byte, id, timestamp string, body []byte) string {
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(id + "." + timestamp + "."))
	mac.Write(body)
	return base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

// SignRequest sets the webhook headers on req as Massdriver would. For tests.
func SignRequest(req *http.Request, secret []byte, id string, body []byte, now time.Time) {
	ts := strconv.FormatInt(now.Unix(), 10)
	req.Header.Set("webhook-id", id)
	req.Header.Set("webhook-timestamp", ts)
	req.Header.Set("webhook-signature", "v1,"+Sign(secret, id, ts, body))
}
