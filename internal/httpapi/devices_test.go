package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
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
