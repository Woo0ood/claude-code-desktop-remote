package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"ccdr/internal/auth"
)

func TestClientDeviceListIncludesSourceAndPush(t *testing.T) {
	devices, err := auth.OpenDevices(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	phone, _, err := devices.Create("Phone", "code", "192.168.1.31")
	if err != nil {
		t.Fatal(err)
	}
	api := NewDeviceAPI(devices, nil)
	api.SetPushCount(func(id string) int { return map[string]int{phone.ID: 2}[id] })
	req := httptest.NewRequest(http.MethodGet, "/api/ext/devices", nil)
	req = req.WithContext(auth.WithDevice(req.Context(), phone))
	rec := httptest.NewRecorder()
	api.list(rec, req)
	var got struct {
		Devices []struct {
			Via, From string
			Push      int
		}
	}
	if err := json.NewDecoder(rec.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	if len(got.Devices) != 1 || got.Devices[0].Via != "code" || got.Devices[0].From != "192.168.1.31" || got.Devices[0].Push != 2 {
		t.Fatalf("devices = %+v", got.Devices)
	}
}

func issueFrom(t *testing.T, host string) (code string, links []auth.PairLink) {
	t.Helper()
	devices, err := auth.OpenDevices(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	phone, _, err := devices.Create("Phone", "code", "192.168.1.31")
	if err != nil {
		t.Fatal(err)
	}
	api := NewDeviceAPI(devices, auth.NewPairLinks("127.0.0.1:8790", "", auth.NewPairCodes(&auth.Limiter{})))
	req := httptest.NewRequest(http.MethodPost, "/api/ext/pair-code", strings.NewReader(`{}`))
	req.Host = host
	req = req.WithContext(auth.WithDevice(req.Context(), phone))
	rec := httptest.NewRecorder()
	api.issue(rec, req)
	var got struct {
		Code  string
		Links []auth.PairLink
	}
	if err := json.NewDecoder(rec.Body).Decode(&got); err != nil {
		t.Fatalf("%d %s", rec.Code, err)
	}
	return got.Code, got.Links
}

func TestClientPairCodeIncludesTheCode(t *testing.T) {
	code, links := issueFrom(t, "127.0.0.1:8790")
	if len(code) != 8 || len(links) != 1 || links[0].URL != "http://127.0.0.1:8790/p/"+code {
		t.Fatalf("code %q links %+v", code, links)
	}
}
