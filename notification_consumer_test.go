package transloadit_test

import (
	"encoding/json"
	"fmt"
	"reflect"
	"testing"

	"github.com/transloadit/go-sdk"
)

const joinedNotification = `{
	"ok":"ASSEMBLY_COMPLETED",
	"results":{"join":[{"name":"joined.jpg","original_id":["a",null,"b"],"cost":0.125}]}
}`

func TestNotificationConsumer(t *testing.T) {
	var status transloadit.NotificationStatus
	if err := json.Unmarshal([]byte(joinedNotification), &status); err != nil {
		t.Fatal(err)
	}
	files := status.Results["join"]
	if len(files) != 1 || files[0] == nil || files[0].Name != "joined.jpg" {
		t.Fatal("expected one joined result")
	}
	file := files[0]
	if file.Cost == nil || *file.Cost != 0.125 {
		t.Fatal("expected a cost of 0.125")
	}

	// If embedded REST views are exposed, legacy helpers must see the same data.
	count := func(info transloadit.AssemblyInfo) int { return len(info.Results["join"]) }
	cost := func(info transloadit.FileInfo) int { return info.Cost }
	if v := reflect.ValueOf(status).FieldByName("AssemblyInfo"); v.IsValid() {
		if got := count(v.Interface().(transloadit.AssemblyInfo)); got != len(files) {
			t.Errorf("status.AssemblyInfo returned %d joined results, want %d", got, len(files))
		}
	}
	if v := reflect.ValueOf(*file).FieldByName("FileInfo"); v.IsValid() {
		if got := cost(v.Interface().(transloadit.FileInfo)); float64(got) != *file.Cost {
			t.Errorf("file.FileInfo returned cost %d, want %g", got, *file.Cost)
		}
	}
}

func TestNotificationFields(t *testing.T) {
	check := func(legacy, notification interface{}, overrides map[string]interface{}) {
		t.Helper()
		src, dst := reflect.TypeOf(legacy), reflect.TypeOf(notification)
		for i := 0; i < dst.NumField(); i++ {
			if f := dst.Field(i); f.Anonymous {
				t.Errorf("%s embeds %s", dst, f.Name)
			}
		}
		for i := 0; i < src.NumField(); i++ {
			want := src.Field(i)
			if override, ok := overrides[want.Name]; ok {
				want.Type = reflect.TypeOf(override)
			}
			if got, ok := dst.FieldByName(want.Name); !ok || got.Type != want.Type || got.Tag != want.Tag {
				t.Errorf("%s.%s should have type %s and tag %q", dst, want.Name, want.Type, want.Tag)
			}
		}
	}
	check(transloadit.AssemblyInfo{}, transloadit.NotificationStatus{}, map[string]interface{}{
		"ParentAssemblyStatus": &transloadit.NotificationStatus{},
		"Uploads":              []*transloadit.NotificationFile{},
		"Results":              map[string][]*transloadit.NotificationFile{},
	})
	check(transloadit.FileInfo{}, transloadit.NotificationFile{}, map[string]interface{}{"Cost": new(float64)})
	ids, ok := reflect.TypeOf(transloadit.NotificationFile{}).FieldByName("OriginalIDs")
	if !ok || ids.Type != reflect.TypeOf([]*string{}) || ids.Tag.Get("json") != "-" {
		t.Error("OriginalIDs must share the original_id wire key with OriginalID")
	}
}

func ExampleNotificationStatus() {
	// In a webhook handler, use the verified status returned by Client.ParseNotification.
	cost := 0.125
	status := transloadit.NotificationStatus{
		Ok: "ASSEMBLY_COMPLETED",
		Results: map[string][]*transloadit.NotificationFile{
			"join": {{Name: "joined.jpg", Cost: &cost}},
		},
	}
	for _, file := range status.Results["join"] {
		if file != nil && file.Cost != nil {
			fmt.Println(file.Name, *file.Cost)
		}
	}
	// Output: joined.jpg 0.125
}
