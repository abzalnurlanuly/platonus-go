package platonus

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func callProfilePartsFixture(t *testing.T, upstream map[string]any) (map[string]any, *fixtureTransport) {
	t.Helper()
	raw, e := json.Marshal(upstream)
	if e != nil {
		t.Fatal(e)
	}
	tr := &fixtureTransport{replies: []clientReply{loginReply(), {status: 200, body: string(raw)}}}
	result := processOperationWithClient(context.Background(), ClientConfig{Origin: "https://university.test", MiniappOrigin: "https://miniapp.test"}, "/profile", []byte(`{"username":"fixture-user","password":"fixture-password"}`), func(config ClientConfig) (*Client, error) { return newClient(config, tr) })
	if result["ok"] != true {
		t.Fatalf("valid display name should keep profile successful: %+v", result)
	}
	profile, ok := result["profile"].(map[string]any)
	if !ok {
		t.Fatal("missing profile envelope")
	}
	return profile, tr
}

func TestProfilePartsObservedRootFieldsAndUnchangedFullName(t *testing.T) {
	display := "Тестұлы Ғалым Тестұлы"
	profile, tr := callProfilePartsFixture(t, map[string]any{"name": display, "firstName": "  Ғалым  ", "lastName": "  Тестұлы  ", "patronymic": "private unused patronymic", "fullName": "private alternate full name", "email": "private@example.test", "studentID": 42})
	expected := map[string]any{"display_name": display, "first_name": "Ғалым", "last_name": "Тестұлы"}
	if !reflect.DeepEqual(profile, expected) {
		t.Fatalf("unexpected public profile: %+v", profile)
	}
	if len(tr.requests) != 2 || tr.requests[0].path != authPath+"/login" || tr.requests[1].path != "/rest/mobile/personInfo/ru" {
		t.Fatal("optional names changed existing API request flow")
	}
	if tr.requests[1].headers.Get("Token") != "session" {
		t.Fatal("optional names changed authentication")
	}
}

func TestProfilePartsInvalidOrMissingPairFallsBackToDisplayName(t *testing.T) {
	cases := []struct {
		name        string
		first, last any
	}{
		{"missing_both", nil, nil}, {"missing_first", nil, "Family"}, {"missing_last", "Given", nil},
		{"empty_first", "", "Family"}, {"blank_last", "Given", " \t "},
		{"numeric_first", 42, "Family"}, {"boolean_last", "Given", true}, {"object_first", map[string]any{"value": "Given"}, "Family"},
		{"control_first", "Gi\x00ven", "Family"}, {"bidi_last", "Given", "Fam\u202eily"},
		{"oversized_first", strings.Repeat("Ж", 201), "Family"}, {"oversized_last", "Given", strings.Repeat("я", 201)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			upstream := map[string]any{"name": "Unchanged Full Display", "firstName": tc.first, "lastName": tc.last}
			profile, _ := callProfilePartsFixture(t, upstream)
			if !reflect.DeepEqual(profile, map[string]any{"display_name": "Unchanged Full Display"}) {
				t.Fatalf("invalid optional pair leaked or changed display: %+v", profile)
			}
		})
	}
	// Similar-looking names at unrelated/nested keys are not evidence of root fields.
	profile, _ := callProfilePartsFixture(t, map[string]any{"name": "Unchanged Full Display", "first_name": "Guess", "last_name": "Guess", "student": map[string]any{"firstName": "Guess", "lastName": "Guess"}})
	if len(profile) != 1 {
		t.Fatal("inferred structured parts from unsupported fields")
	}
}

func TestProfilePartsUnicodeLimitAndWhitespaceNormalization(t *testing.T) {
	first, last := strings.Repeat("Ғ", 200), strings.Repeat("Ә", 200)
	profile, _ := callProfilePartsFixture(t, map[string]any{"name": "Full Display", "firstName": first, "lastName": last})
	if profile["first_name"] != first || profile["last_name"] != last {
		t.Fatal("Unicode limit counted bytes instead of characters")
	}
	profile, _ = callProfilePartsFixture(t, map[string]any{"name": "Full Display", "firstName": "  Анна-Мария \t ", "lastName": "  О’Коннор\n  "})
	if profile["first_name"] != "Анна-Мария" || profile["last_name"] != "О’Коннор" {
		t.Fatal("structured fields were reordered, split, or not normalized")
	}
}

func TestProfileOptionalFullNameAndPatronymicNeverReplaceDisplayName(t *testing.T) {
	cases := []struct {
		name, wantFull, wantPatronymic string
		full, patronymic               any
	}{
		{"valid", "Family First Parent", "Parent", " Family  First \t Parent ", " Parent "},
		{"absent", "", "", nil, nil},
		{"wrong_types", "", "", map[string]any{"value": "private"}, true},
		{"controls", "", "", "Family\x00First", "Par\u202eent"},
		{"too_long", "", "", strings.Repeat("Ж", 513), strings.Repeat("Ә", 201)},
		{"full_only", "Family First", "", "Family First", nil},
		{"patronymic_only", "", "Parent", nil, "Parent"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := json.Marshal(map[string]any{"name": "First Family", "fullName": tc.full, "patronymic": tc.patronymic, "photo": "private-photo", "password": "private-password"})
			if err != nil {
				t.Fatal(err)
			}
			client, tr := fixtureClient(t, loginReply(), clientReply{status: 200, body: string(raw)})
			loginFixture(t, client)
			profile, err := client.GetProfile(context.Background())
			if err != nil || profile.Name != "First Family" || len(tr.requests) != 2 {
				t.Fatal("optional metadata changed the established display-name or request flow")
			}
			for _, item := range []struct {
				got  *string
				want string
			}{{profile.FullName, tc.wantFull}, {profile.Patronymic, tc.wantPatronymic}} {
				if item.want == "" && item.got != nil || item.want != "" && (item.got == nil || *item.got != item.want) {
					t.Fatal("invalid optional name metadata")
				}
			}
			encoded, _ := json.Marshal(profile)
			if strings.Contains(string(encoded), "private-photo") || strings.Contains(string(encoded), "private-password") {
				t.Fatal("unrelated upstream profile data escaped the typed profile")
			}
		})
	}
}
