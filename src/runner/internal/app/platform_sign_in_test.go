package app

import (
	"encoding/base64"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/link"
)

func TestFetchedPlatformCredentialsAreMaskedFirst(t *testing.T) {
	t.Parallel()
	const document = `{"private_key":"fixture-cloud\nprivate-key"}`
	const token = "fixture-cloud-bearer-token"
	filter := link.NewCheckedOutgoingFilter(func() ([]string, error) { return nil, nil })
	material := &linkv1.GetSignInResponse_Platform{Platform: &linkv1.PlatformSecret{
		Platform:  "bedrock",
		Variables: []*linkv1.SecretVariable{{Name: "AWS_BEARER_TOKEN_BEDROCK", Value: token}},
	}}
	caller := &signInCallerDouble{reply: &linkv1.GetSignInResponse{Material: material, Revision: 1}}
	fetcher := filteredSignIns{calls: caller, filter: filter}
	if _, err := fetcher.GetSignIn(t.Context(), signInAppTestID); err != nil || !filter.ContainsSecret(token) {
		t.Fatalf("The cloud fetch did not register the bearer token: %v", err)
	}
	material.Platform = &linkv1.PlatformSecret{Platform: "vertex", CredentialsFile: []byte(document)}
	if _, err := fetcher.GetSignIn(t.Context(), signInAppTestID); err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{"fixture-cloud\nprivate-key", `fixture-cloud\nprivate-key`,
		base64.StdEncoding.EncodeToString([]byte(document))} {
		if !filter.ContainsSecret(value) {
			t.Error("The cloud fetch omitted a spelling of the credential file or its private key.")
		}
	}
	material.Platform.Variables = []*linkv1.SecretVariable{{Name: "GOOGLE_APPLICATION_CREDENTIALS", Value: "/owner.json"}}
	if reply, err := fetcher.GetSignIn(t.Context(), signInAppTestID); err == nil || reply != nil {
		t.Fatal("The platform reply supplied its own local credentials path.")
	}
}
