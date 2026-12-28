package core

import (
	"bytes"
	"strings"
	"testing"

	"github.com/Uqda/Core/src/config"
	"github.com/gologme/log"
)

// Listen URIs can carry a link password. Whatever goes wrong with one, the
// password must not reach the log.
func TestListenerErrorsDoNotLogPasswords(t *testing.T) {
	cfg := config.GenerateConfig()
	requireNoError(t, cfg.GenerateSelfSignedCertificate())
	for _, uri := range []string{
		"tcp://192.0.2.1:1?password=hunter2-secret",        // an address this host does not have
		"tcp://127.0.0.1:bad port?password=hunter2-secret", // not a valid URI
		"nonsense://127.0.0.1:0?password=hunter2-secret",
	} {
		var out bytes.Buffer
		logger := log.New(&out, "", 0)
		logger.EnableLevel("error")
		node, err := New(cfg.Certificate, logger, ListenAddress(uri))
		if err != nil {
			if strings.Contains(err.Error(), "hunter2-secret") {
				t.Errorf("%s: returned error exposes the password: %v", uri, err)
			}
			continue
		}
		node.Stop()
		if out.Len() == 0 {
			t.Errorf("%s: the failure was not reported", uri)
		}
		if strings.Contains(out.String(), "hunter2-secret") {
			t.Errorf("%s: the log exposes the password: %s", uri, out.String())
		}
	}
}
