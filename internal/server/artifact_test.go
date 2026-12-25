package server

import (
	"testing"
	"testing/synctest"
	"time"
)

func TestArtifactPreviewLifetime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var previews artifactPreviews
		token := previews.issue("site", 3, "http://localhost:1234")
		time.Sleep(59 * time.Minute)
		if got := previews.lookup(token); got.id != "site" || got.revision != 3 {
			t.Fatal("lost active preview")
		}
		time.Sleep(time.Minute)
		if got := previews.lookup(token); got.origin != "" {
			t.Fatal("accepted expired preview")
		}
		previews.issue("site", 4, "http://localhost:1234")
		if len(previews.tokens) != 1 {
			t.Fatal("kept expired preview")
		}
	})
}
