package httpapi

import (
	"encoding/json"
	"testing"

	"github.com/vioira/viorka/internal/proxy"
)

func TestPortAllocationHTTP(t *testing.T) {
	f := setup(t, "admin")
	node, _ := f.enroll()
	path := "/api/v1/nodes/" + node + "/port-allocations"
	req := proxy.PortMappingRange{PortMapping: proxy.PortMapping{PublicHost: "relay.example", PrivateHost: "10.0.0.7", PublicPort: 30000, PrivatePort: 443, Owner: "provider", State: "assigned", Transport: "tcp"}, Count: 2}
	if res := f.request("POST", path, req, true); res.StatusCode != 400 {
		t.Fatal("single create accepted range", read(res))
	} else {
		res.Body.Close()
	}
	res := f.request("POST", path+"/import", req, true)
	if res.StatusCode != 201 {
		t.Fatal(read(res))
	}
	var page proxy.PortAllocationPage
	if err := json.NewDecoder(res.Body).Decode(&page); err != nil || len(page.Items) != 2 {
		t.Fatal(page, err)
	}
	res.Body.Close()
	if res = f.request("GET", path+"?limit=1", nil, true); res.StatusCode != 200 {
		t.Fatal(read(res))
	}
	if err := json.NewDecoder(res.Body).Decode(&page); err != nil || page.NextCursor == "" || len(page.Items) != 1 {
		t.Fatal(page, err)
	}
	res.Body.Close()
	item := page.Items[0]
	item.State = "inactive"
	if res = f.request("PUT", path+"/"+item.ID, item.PortMapping, true); res.StatusCode != 200 {
		t.Fatal(read(res))
	}
	res.Body.Close()
	if res = f.request("DELETE", path+"/"+item.ID, nil, true); res.StatusCode != 204 {
		t.Fatal(read(res))
	}
	res.Body.Close()
	for _, role := range []string{"operator", "viewer"} {
		actor := setup(t, role)
		if res = actor.request("POST", path, req.PortMapping, true); res.StatusCode != 403 {
			t.Fatal(role, read(res))
		}
		res.Body.Close()
	}
}
