package api

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/SafwanGanz/Sonicos/internal/functions/privacy"
)

func TestDashboardExtendedSettingsShieldsAndFAQ(t *testing.T) {
	t.Cleanup(func() { privacy.Default().ResetForTest() })
	srv, _, tok := newTestAPIServer(t)
	h := srv.Handler()

	// 1. Settings PUT/GET for anti-edit & anti-call
	rec := doAuthRequest(t, h, tok, http.MethodPut, "/settings", map[string]any{
		"bot_name":          "Sonicos",
		"antiedit_target":   "owner",
		"anticall_enabled":  true,
		"anticall_message":  "Please message instead.",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT /settings status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = doAuthRequest(t, h, tok, http.MethodGet, "/settings", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /settings status=%d", rec.Code)
	}
	var st settingsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil {
		t.Fatalf("decode settings: %v", err)
	}
	if st.AntiEditTarget != "owner" || !st.AntiCallEnabled || st.AntiCallMessage != "Please message instead." {
		t.Fatalf("unexpected settings response: %+v", st)
	}

	// 2. Group PATCH/GET for new shields & top_digest
	rec = doAuthRequest(t, h, tok, http.MethodPatch, "/groups/1203630001@g.us", map[string]any{
		"anti_tag":           true,
		"anti_tag_limit":     6,
		"anti_tag_mode":      "delete",
		"anti_foreign":       true,
		"anti_foreign_allow": []string{"1", "91"},
		"anti_demote":        true,
		"anti_promote":       true,
		"top_digest":         "daily",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH /groups status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = doAuthRequest(t, h, tok, http.MethodGet, "/groups/1203630001@g.us", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /groups/id status=%d", rec.Code)
	}
	var gr groupResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &gr); err != nil {
		t.Fatalf("decode group: %v", err)
	}
	if !gr.AntiTag || gr.AntiTagLimit != 6 || gr.AntiTagMode != "delete" ||
		!gr.AntiForeign || len(gr.AntiForeignAllow) != 2 ||
		!gr.AntiDemote || !gr.AntiPromote || gr.TopDigest != "daily" {
		t.Fatalf("unexpected group response: %+v", gr)
	}

	// 3. Group FAQ CRUD
	rec = doAuthRequest(t, h, tok, http.MethodPost, "/groups/1203630001@g.us/faq", map[string]any{
		"trigger_type": "keyword",
		"pattern":      "rules",
		"aliases":      []string{"rule"},
		"response":     "No spam!",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /faq status=%d body=%s", rec.Code, rec.Body.String())
	}
	var created struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &created)
	if created.ID == "" {
		t.Fatal("expected created FAQ ID")
	}

	rec = doAuthRequest(t, h, tok, http.MethodGet, "/groups/1203630001@g.us/faq", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /faq status=%d", rec.Code)
	}
	var listResp struct {
		Items []struct {
			ID      string `json:"id"`
			Pattern string `json:"pattern"`
		} `json:"items"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &listResp)
	if len(listResp.Items) != 1 || listResp.Items[0].Pattern != "rules" {
		t.Fatalf("unexpected FAQ list: %+v", listResp)
	}

	rec = doAuthRequest(t, h, tok, http.MethodDelete, "/groups/1203630001@g.us/faq/"+created.ID, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("DELETE /faq status=%d body=%s", rec.Code, rec.Body.String())
	}
}
