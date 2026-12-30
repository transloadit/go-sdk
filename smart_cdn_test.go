package transloadit

import (
	"net/url"
	"testing"
	"time"
)

// The expected URLs were created once with getSignedSmartCdnUrl from
// @transloadit/utils, the JavaScript implementation.
func TestCreateSignedSmartCDNUrlSpecialCharacters(t *testing.T) {
	t.Parallel()

	const slugs = "https://foo_workspace.tlcdn.com/foo_template/"
	tests := []struct {
		name string
		opts SignedSmartCDNUrlOptions
		key  string
		want string
	}{
		{
			name: "unreserved characters",
			opts: SignedSmartCDNUrlOptions{Input: "az-AZ_09.~", URLParams: url.Values{"k-_.~": {"az-AZ_09.~"}}},
			want: slugs + "az-AZ_09.~?auth_key=foo_key&exp=1714525200000&k-_.%7E=az-AZ_09.%7E&sig=sha256%3A9c80502e838d4a18cfaea48ab2554dcf735a3b1fc3f50cd3168f94ea4531c596",
		},
		{
			name: "spaces",
			opts: SignedSmartCDNUrlOptions{Input: "my holiday photo.jpg", URLParams: url.Values{"a key": {"a value"}}},
			want: slugs + "my%20holiday%20photo.jpg?a+key=a+value&auth_key=foo_key&exp=1714525200000&sig=sha256%3A8e8519a27e02a63a49ba9d769ec2def80c157c8ccd83112167b72ba5484eba22",
		},
		{
			name: "parentheses",
			opts: SignedSmartCDNUrlOptions{Input: "photo (1).jpg", URLParams: url.Values{"k(1)": {"v (1)"}}},
			want: slugs + "photo%20(1).jpg?auth_key=foo_key&exp=1714525200000&k%281%29=v+%281%29&sig=sha256%3Abc94bd625aee747697fac550ea34c7df565927afd0951b1dae4fbcda5751ae85",
		},
		{
			name: "exclamation mark, apostrophe and asterisk",
			opts: SignedSmartCDNUrlOptions{Input: "it's!*.jpg", URLParams: url.Values{"k!'*": {"it's!*"}}},
			want: slugs + "it's!*.jpg?auth_key=foo_key&exp=1714525200000&k%21%27*=it%27s%21*&sig=sha256%3A690beb06cad0cb6fade6775b675ecfb5d4bcbdd097e79f2f16276a4c5e1c9df9",
		},
		{
			name: "plus, tilde, ampersand, equals sign and percent sign",
			opts: SignedSmartCDNUrlOptions{Input: "a+b~c&d=e%f%20g", URLParams: url.Values{"a+b~c&d=e%f": {"a+b~c&d=e%20f"}}},
			want: slugs + "a%2Bb~c%26d%3De%25f%2520g?a%2Bb%7Ec%26d%3De%25f=a%2Bb%7Ec%26d%3De%2520f&auth_key=foo_key&exp=1714525200000&sig=sha256%3A2b68267a27b45fa9085baa1850c3692200f6bd91b3fd6010ee6acf595b6c7b21",
		},
		{
			name: "other ASCII characters",
			opts: SignedSmartCDNUrlOptions{Input: "$,/:;?@#[]\"<>\\^`{|}\n", URLParams: url.Values{"$,/:;?@#": {"[]\"<>\\^`{|}\n"}}},
			want: slugs + "%24%2C%2F%3A%3B%3F%40%23%5B%5D%22%3C%3E%5C%5E%60%7B%7C%7D%0A?%24%2C%2F%3A%3B%3F%40%23=%5B%5D%22%3C%3E%5C%5E%60%7B%7C%7D%0A&auth_key=foo_key&exp=1714525200000&sig=sha256%3Ac78cfa7de99b5dd6d49dc97b4a6fafaf8d7db4fa52bfa88c9b94d474a2a052af",
		},
		{
			name: "slashes",
			opts: SignedSmartCDNUrlOptions{Input: "/a//b/../c.jpg/", URLParams: url.Values{"path": {"/a/b/"}}},
			want: slugs + "%2Fa%2F%2Fb%2F..%2Fc.jpg%2F?auth_key=foo_key&exp=1714525200000&path=%2Fa%2Fb%2F&sig=sha256%3Ac16cbff350daa35a70f038b115ca615fdd25d6318ae220e98ff34846adbde7dc",
		},
		{
			name: "non-ASCII characters",
			opts: SignedSmartCDNUrlOptions{Input: "Grüße/日本語.jpg", URLParams: url.Values{"ключ": {"é"}}},
			want: slugs + "Gr%C3%BC%C3%9Fe%2F%E6%97%A5%E6%9C%AC%E8%AA%9E.jpg?auth_key=foo_key&exp=1714525200000&%D0%BA%D0%BB%D1%8E%D1%87=%C3%A9&sig=sha256%3Ab96532703ce56684af2b5a050a64be078bb81f1c415307a11111599ee333634f",
		},
		{
			name: "emoji",
			opts: SignedSmartCDNUrlOptions{Input: "party 🎉👩‍💻.png", URLParams: url.Values{"🎉": {"👩‍💻"}}},
			want: slugs + "party%20%F0%9F%8E%89%F0%9F%91%A9%E2%80%8D%F0%9F%92%BB.png?auth_key=foo_key&exp=1714525200000&%F0%9F%8E%89=%F0%9F%91%A9%E2%80%8D%F0%9F%92%BB&sig=sha256%3A4ebfd307b4db9034ce7e9cae1434b6649571b617db35faec2609078792cdc1c0",
		},
		{
			name: "empty values",
			opts: SignedSmartCDNUrlOptions{Input: "", URLParams: url.Values{"empty": {""}, "": {"no key"}, "none": {}}},
			want: slugs + "?=no+key&auth_key=foo_key&empty=&exp=1714525200000&sig=sha256%3A0f46ba6c242de0fb8b2f4eaeca200a7bcf9295d4d2a9cf3ceddf9ae107d8e2d9",
		},
		{
			name: "repeated parameters",
			opts: SignedSmartCDNUrlOptions{Input: "a.jpg", URLParams: url.Values{"z": {"2", "", "1", "2"}, "a": {"b c", "a*"}}},
			want: slugs + "a.jpg?a=b+c&a=a*&auth_key=foo_key&exp=1714525200000&z=2&z=&z=1&z=2&sig=sha256%3A24337b273ac27c482d586cc05b83f9e8a74e044980e0939e8c63007dc51cb90f",
		},
		{
			name: "sort order",
			opts: SignedSmartCDNUrlOptions{Input: "a.jpg", URLParams: url.Values{
				"～": {"5"}, "😀": {"4"}, "é": {"3"}, "b": {"2"}, "a": {"1"}, "a b": {"6"}, "B": {"0"}, "zz": {"7"}, "a!": {"8"},
			}},
			want: slugs + "a.jpg?B=0&a=1&a+b=6&a%21=8&auth_key=foo_key&b=2&exp=1714525200000&zz=7&%C3%A9=3&%F0%9F%98%80=4&%EF%BD%9E=5&sig=sha256%3A2c0117b0f636ff2622b24c22b283fd4e4fb4ef4a2c707037b9e7c0a96eb9b7d4",
		},
		{
			name: "workspace and template",
			opts: SignedSmartCDNUrlOptions{Workspace: "my work(space)", Template: "my template+(1)", Input: "a.jpg"},
			want: "https://my%20work(space).tlcdn.com/my%20template%2B(1)/a.jpg?auth_key=foo_key&exp=1714525200000&sig=sha256%3A8987c67260c4db68205c45e0c894a4b8df6b39c5fc024cc29b3fdaeb6f175964",
		},
		{
			name: "auth key",
			opts: SignedSmartCDNUrlOptions{Input: "a.jpg"},
			key:  "foo key~*",
			want: slugs + "a.jpg?auth_key=foo+key%7E*&exp=1714525200000&sig=sha256%3A319e22d53bad1b7071b65611802938cab01d36659ba6c34ee7690d1341349c03",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.key == "" {
				tt.key = "foo_key"
			}
			if tt.opts.Workspace == "" {
				tt.opts.Workspace = "foo_workspace"
				tt.opts.Template = "foo_template"
			}
			tt.opts.ExpiresAt = time.Date(2024, 5, 1, 1, 0, 0, 0, time.UTC)

			client := NewClient(Config{AuthKey: tt.key, AuthSecret: "foo_secret"})
			if got := client.CreateSignedSmartCDNUrl(tt.opts); got != tt.want {
				t.Errorf("Expected URL:\n%s\nGot:\n%s", tt.want, got)
			}
		})
	}
}

func TestCreateSignedSmartCDNUrlInvalidUTF8KeysAreStable(t *testing.T) {
	t.Parallel()

	client := NewClient(Config{AuthKey: "foo_key", AuthSecret: "foo_secret"})
	opts := SignedSmartCDNUrlOptions{
		Workspace: "foo_workspace",
		Template:  "foo_template",
		Input:     "a.jpg",
		URLParams: url.Values{"\xfd": {"1"}, "\xfe": {"2"}, "\xff": {"3"}},
		ExpiresAt: time.Unix(1714525200, 0),
	}
	want := client.CreateSignedSmartCDNUrl(opts)
	for i := 0; i < 50; i++ {
		if got := client.CreateSignedSmartCDNUrl(opts); got != want {
			t.Fatalf("got %s, want %s", got, want)
		}
	}
}

func TestCreateSignedSmartCDNUrlReplacesReservedParams(t *testing.T) {
	t.Parallel()

	client := NewClient(Config{AuthKey: "foo_key", AuthSecret: "foo_secret"})
	opts := SignedSmartCDNUrlOptions{
		Workspace: "foo_workspace",
		Template:  "foo_template",
		Input:     "a.jpg",
		ExpiresAt: time.Unix(1714525200, 0),
	}
	want := client.CreateSignedSmartCDNUrl(opts)
	opts.URLParams = url.Values{"sig": {"x", "y"}, "auth_key": {"x"}, "exp": {"1"}}
	if got := client.CreateSignedSmartCDNUrl(opts); got != want {
		t.Errorf("got %s, want %s", got, want)
	}
	if got := len(opts.URLParams["sig"]); got != 2 {
		t.Errorf("the parameters of the caller were changed")
	}
}
