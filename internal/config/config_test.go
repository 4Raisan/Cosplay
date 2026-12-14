package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestConfigSelfHealingAndPartialUpdates(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("COSPLAY_HOME", dir)

	// Write corrupt runtime.json to test backup + recovery
	rtPath := filepath.Join(dir, "runtime.json")
	if err := os.WriteFile(rtPath, []byte("{corrupt json"), 0o600); err != nil {
		t.Fatal(err)
	}

	mgr, err := NewManager()
	if err != nil {
		t.Fatalf("NewManager failed: %v", err)
	}
	if mgr.Runtime.Get().APIAuthToken == "" {
		t.Fatal("expected generated auth token after corrupt recovery")
	}

	backups, _ := filepath.Glob(filepath.Join(dir, "runtime.json.corrupt.*.bak"))
	if len(backups) != 1 {
		t.Fatalf("expected 1 corrupt backup file, got %d", len(backups))
	}

	// Partial runtime update: setting rate_limit_requests=0 must persist 0 and keep server_port
	zero := 0
	updatedRT, err := mgr.Runtime.Update(RuntimePatch{RateLimitRequests: &zero})
	if err != nil {
		t.Fatal(err)
	}
	if updatedRT.RateLimitRequests != 0 || updatedRT.ServerPort != 8082 {
		t.Fatalf("unexpected runtime after partial patch: %+v", updatedRT)
	}

	// Partial routing update must not wipe other slots
	p, err := mgr.Providers.Add(ProviderRecord{
		Name:    "Ollama",
		ApiType: ApiLocal,
		BaseURL: "http://127.0.0.1:11434",
		Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}

	defRef := p.ID + ":llama3.2:latest"
	fastRef := p.ID + ":qwen2.5:3b"
	if _, err := mgr.Routing.Update(RoutingPatch{
		DefaultModel:   PatchString{Set: true, Value: &defRef},
		FastTasksModel: PatchString{Set: true, Value: &fastRef},
	}); err != nil {
		t.Fatal(err)
	}

	newDef := p.ID + ":llama3.3:70b"
	afterPartial, err := mgr.Routing.Update(RoutingPatch{
		DefaultModel: PatchString{Set: true, Value: &newDef},
	})
	if err != nil {
		t.Fatal(err)
	}
	if afterPartial.FastTasksModel == nil || *afterPartial.FastTasksModel != fastRef {
		t.Fatalf("partial routing update wiped fast_tasks_model: %+v", afterPartial)
	}

	// SetModels must preserve working verdict on refresh
	if err := mgr.Providers.SetModels(p.ID, []ModelRecord{
		{ModelID: "llama3.2:latest", DisplayName: "llama3.2:latest", Status: ModelUnchecked},
	}); err != nil {
		t.Fatal(err)
	}
	if err := mgr.Providers.SetModelStatus(p.ID, "llama3.2:latest", ModelWorking, nil, true); err != nil {
		t.Fatal(err)
	}
	if err := mgr.Providers.SetModels(p.ID, []ModelRecord{
		{ModelID: "llama3.2:latest", DisplayName: "llama3.2:latest", Status: ModelUnchecked},
		{ModelID: "qwen2.5:3b", DisplayName: "qwen2.5:3b", Status: ModelUnchecked},
	}); err != nil {
		t.Fatal(err)
	}
	models := mgr.Providers.GetModels(p.ID)
	if len(models) != 2 || models[0].Status != ModelWorking {
		t.Fatalf("expected working verdict preserved across refresh, got %+v", models)
	}

	// MarkModelUsed should deduplicate in memory
	mgr.ModelCaps.MarkModelUsed(p.ID, "llama3.2:latest", 5)
	capRec, ok := mgr.ModelCaps.Get(p.ID, "llama3.2:latest")
	if !ok || !capRec.Verified {
		t.Fatalf("expected cap record persisted, got %+v", capRec)
	}
}

func TestProviderSummaryIncludesCustomHeaders(t *testing.T) {
	t.Setenv("COSPLAY_HOME", t.TempDir())
	mgr, err := NewManager()
	if err != nil {
		t.Fatal(err)
	}
	added, err := mgr.Providers.Add(ProviderRecord{
		Name:          "OpenRouter",
		ApiType:       ApiOpenAICompat,
		BaseURL:       "https://openrouter.ai/api/v1",
		APIKey:        "secret",
		CustomHeaders: map[string]string{"X-Title": "keep-me"},
		Enabled:       true,
	})
	if err != nil {
		t.Fatal(err)
	}
	summary, ok := mgr.Providers.Summary(added.ID)
	if !ok || summary.CustomHeaders["X-Title"] != "keep-me" {
		t.Fatalf("summary dropped custom headers: %+v", summary)
	}
	if summary.HasAPIKey != true {
		t.Fatal("expected has_api_key")
	}

	// Omitting custom_headers must not wipe headers already stored.
	name := "OpenRouter"
	_, found, err := mgr.Providers.Update(added.ID, ProviderPatch{Name: &name})
	if err != nil || !found {
		t.Fatalf("update: found=%v err=%v", found, err)
	}
	got, _ := mgr.Providers.Get(added.ID)
	if got.CustomHeaders["X-Title"] != "keep-me" {
		t.Fatalf("omitted patch wiped headers: %+v", got.CustomHeaders)
	}
}

func TestSetModelStatusIgnoresDeletedProvider(t *testing.T) {
	dir := t.TempDir()
	ps := NewProviderStore(dir)
	added, err := ps.Add(ProviderRecord{
		Name:    "Gone",
		ApiType: ApiLocal,
		BaseURL: "http://127.0.0.1:9",
		Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := ps.SetModels(added.ID, []ModelRecord{{ModelID: "m", Status: ModelUnchecked}}); err != nil {
		t.Fatal(err)
	}
	if ok, err := ps.Delete(added.ID); err != nil || !ok {
		t.Fatalf("delete: ok=%v err=%v", ok, err)
	}
	msg := "late"
	if err := ps.SetModelStatus(added.ID, "m", ModelFailed, &msg, true); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(ps.path())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), added.ID) {
		t.Fatalf("deleted provider was written back: %s", raw)
	}
}
