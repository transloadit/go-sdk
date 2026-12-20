package transloadit

import (
	"reflect"
	"testing"
)

func TestTemplateCredentials(t *testing.T) {
	t.Parallel()

	client := setup(t)
	templateCredentialName := generateTemplateName()

	templateCredentialPost := NewTemplateCredential()
	templateCredentialPost.Name = templateCredentialName
	templateCredentialPost.Type = "s3"
	templateCredentialContent := map[string]interface{}{
		"key":           "xyxy",
		"secret":        "xyxyxyxy",
		"bucket":        "mybucket.example.com",
		"bucket_region": "us-east-1",
	}
	templateCredentialPost.Content = templateCredentialContent

	// Step 1: Create a brand new templateCredential
	id, err := client.CreateTemplateCredential(ctx, templateCredentialPost)
	if err != nil {
		t.Error(err)
	}
	if id == "" {
		t.Error("no templateCredentialPost id returned")
	}

	// Step 2: Retrieve new templateCredential created and assert its properties
	var templateCredential TemplateCredential
	if templateCredential, err = client.GetTemplateCredential(ctx, id); err != nil {
		t.Error(err)
	}
	checkTemplateCredential(t, templateCredential, templateCredentialName, templateCredentialContent, "s3")

	// Step 3: List all Template credentials and assume that the created templateCredential is present
	list, err := client.ListTemplateCredential(ctx, nil)
	if err != nil {
		t.Error(err)
	}
	found := false
	for _, cred := range list.TemplateCredential {
		if cred.ID == id {
			checkTemplateCredential(t, cred, templateCredentialName, templateCredentialContent, "s3")
			found = true
		}
	}
	if !found {
		t.Errorf("Created TemplateCredential not found id=%s", id)
	}
	// Step 4 : Update the Template credential.
	// Keep the same type because the API does not allow changing credential type.
	newTemplateCredentialPost := NewTemplateCredential()
	newtemplateCredentialName := templateCredentialName + "updated"
	newTemplateCredentialPost.Name = newtemplateCredentialName
	newTemplateCredentialPost.Type = "s3"
	newtemplateCredentialContent := map[string]interface{}{
		"key":           "updated-key",
		"secret":        "updated-secret",
		"bucket":        "updated-bucket.example.com",
		"bucket_region": "eu-central-1",
	}
	newTemplateCredentialPost.Content = newtemplateCredentialContent
	err = client.UpdateTemplateCredential(ctx, id, newTemplateCredentialPost)
	if err != nil {
		t.Error(err)
	}

	// Step 5 : Check the updated Template credential
	var newTemplateCredential TemplateCredential
	if newTemplateCredential, err = client.GetTemplateCredential(ctx, id); err != nil {
		t.Error(err)
	}
	checkTemplateCredential(t, newTemplateCredential, newtemplateCredentialName, newtemplateCredentialContent, "s3")

	// Step 6: Delete test templateCredential
	if err := client.DeleteTemplateCredential(ctx, id); err != nil {
		t.Error(err)
	}

	// Step 7: Assert templateCredential has been deleted
	_, err = client.GetTemplateCredential(ctx, id)
	if err.(RequestError).Code != "TEMPLATE_CREDENTIALS_NOT_READ" {
		t.Error("templateCredentialPost has not been deleted")
	}
}

func checkTemplateCredential(t *testing.T, cred TemplateCredential, templateCredentialName string, expected map[string]interface{}, expectedType string) {
	if cred.Name != templateCredentialName {
		t.Error("wrong templateCredentialPost name")
	}
	if cred.Type != expectedType {
		t.Error("wrong templateCredentialPost type")
	}
	if !templateCredentialContentMatches(expectedType, expected, cred.Content) {
		t.Error("wrong templateCredentialPost content")
	}
}

func templateCredentialContentMatches(expectedType string, expected, actual map[string]interface{}) bool {
	secret, _ := expected["secret"].(string)
	if expectedType == "s3" && secret != "" {
		expected = copyCredentialContent(expected)
		expected["secret"] = "********"
	}
	return reflect.DeepEqual(actual, expected)
}

func copyCredentialContent(src map[string]interface{}) map[string]interface{} {
	dst := make(map[string]interface{}, len(src))
	for key, value := range src {
		dst[key] = value
	}
	return dst
}

func TestTemplateCredentialContentMatches(t *testing.T) {
	type content = map[string]interface{}
	posted := content{"key": "fake-key", "secret": "fake-secret"}
	masked := content{"key": "fake-key", "secret": "********"}
	tests := []struct {
		name, kind       string
		expected, actual content
		want             bool
	}{
		{"masked", "s3", posted, masked, true},
		{"plaintext", "s3", posted, posted, false},
		{"short mask", "s3", posted, content{"key": "fake-key", "secret": "*******"}, false},
		{"long mask", "s3", posted, content{"key": "fake-key", "secret": "*********"}, false},
		{"wrong key", "s3", posted, content{"key": "other", "secret": "********"}, false},
		{"missing key", "s3", posted, content{"secret": "********"}, false},
		{"missing secret", "s3", posted, content{"key": "fake-key"}, false},
		{"extra field", "s3", posted, content{"key": "fake-key", "secret": "********", "extra": true}, false},
		{"empty secret", "s3", content{"secret": ""}, content{"secret": ""}, true},
		{"no secret", "s3", content{}, content{}, true},
		{"other type", "ftp", posted, posted, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			expected := copyCredentialContent(tt.expected)
			actual := copyCredentialContent(tt.actual)
			if got := templateCredentialContentMatches(tt.kind, expected, actual); got != tt.want {
				t.Errorf("content match = %t, want %t", got, tt.want)
			}
			if !reflect.DeepEqual(expected, tt.expected) || !reflect.DeepEqual(actual, tt.actual) {
				t.Error("comparison mutated input")
			}
		})
	}
}
