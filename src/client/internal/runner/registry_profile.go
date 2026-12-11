package runner

import (
	"context"
	"encoding/json"
	"errors"
	"runtime"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/registryhome"
)

const cursorRegistryLinux = ".config/cursor/auth.json"
const cursorRegistryMac = ".cursor/auth.json"
const agyScopeLinux = ".config/" + antigravityScope
const agyScopeMac = "Library/Application Support/" + antigravityScope

// Keep the account's original layout when publishing a renewed credential from another OS.
func accountFile(files map[string][]byte, a, b string) (string, bool) {
	_, x := files[a]
	_, y := files[b]
	if x == y {
		return "", false
	}
	if x {
		return a, true
	}
	return b, true
}

func profileSession(harness string, document []byte) []byte {
	d, ok := registryhome.Decode(document)
	if !ok {
		return document
	}
	switch {
	case harness == cursorHarness && d.Agent == cursorHarness:
		if path, ok := accountFile(d.Files, cursorRegistryLinux, cursorRegistryMac); ok {
			return d.Files[path]
		}
	case harness == antigravityHarness && d.Agent == antigravityProfile.nativeRegistryID && d.NativeACP:
		path, scoped := accountFile(d.Files, agyScopeLinux, agyScopeMac)
		_, linuxScope := d.Files[agyScopeLinux]
		_, macScope := d.Files[agyScopeMac]
		if scoped || (!linuxScope && !macScope) {
			pair := antigravityPair{d.Files[antigravityToken], d.Files[path]}
			if pair.valid() && (!scoped || len(pair.scope) > 0) {
				return pair.document()
			}
		}
	}
	return nil
}

func renewedProfileDocument(harness string, stored, fresh []byte) ([]byte, error) {
	d, ok := registryhome.Decode(stored)
	if !ok {
		if harness == antigravityHarness {
			old, oldOK := decodeAntigravityPair(stored)
			next, nextOK := decodeAntigravityPair(fresh)
			if !oldOK || !nextOK || (len(old.scope) > 0) != (len(next.scope) > 0) {
				return nil, errHarnessHome
			}
		}
		return fresh, nil
	}
	if profileSession(harness, stored) == nil {
		return nil, errHarnessHome
	}
	switch harness {
	case cursorHarness:
		path, _ := accountFile(d.Files, cursorRegistryLinux, cursorRegistryMac)
		if !cursorSessionValid(fresh) {
			return nil, errHarnessHome
		}
		d.Files[path] = fresh
	case antigravityHarness:
		path, scoped := accountFile(d.Files, agyScopeLinux, agyScopeMac)
		pair, ok := decodeAntigravityPair(fresh)
		if !ok || scoped != (len(pair.scope) > 0) {
			return nil, errHarnessHome
		}
		if scoped {
			d.Files[path] = pair.scope
		}
		d.Files[antigravityToken] = pair.token
	default:
		return nil, errHarnessHome
	}
	data, err := json.Marshal(d)
	if _, ok := registryhome.Decode(data); !ok || err != nil {
		return nil, errHarnessHome
	}
	return data, nil
}

// The write is conditional even after the fetch. A concurrent renewal wins only once.
func publishProfileSession(ctx context.Context, fetcher SignInFetcher, store SignInStore, harness, id string, base uint64, fresh []byte) (*linkv1.PutSignInResponse, error) {
	if store == nil || fetcher == nil {
		return nil, errors.New("profile session store unavailable")
	}
	saved, err := fetcher.GetSignIn(ctx, id)
	if err != nil {
		return nil, err
	}
	if saved.GetRevision() != base {
		return &linkv1.PutSignInResponse{Revision: saved.GetRevision()}, nil
	}
	document, err := renewedProfileDocument(harness, saved.GetSessionDocument(), fresh)
	if err != nil {
		return nil, err
	}
	return store.PutSignIn(ctx, &linkv1.PutSignInRequest{SignInId: id, BaseRevision: base, Document: &linkv1.PutSignInRequest_SessionDocument{SessionDocument: document}})
}

func localizeRegistryHome(doc registryhome.Document) bool {
	if doc.Agent == antigravityProfile.nativeRegistryID && doc.NativeACP {
		local, foreign := agyScopeLinux, agyScopeMac
		if runtime.GOOS == "darwin" {
			local, foreign = foreign, local
		}
		return moveRegistryFile(doc, local, foreign)
	}
	return localizeCursorRegistryHome(doc)
}

func moveRegistryFile(doc registryhome.Document, local, foreign string) bool {
	if data, ok := doc.Files[foreign]; ok {
		if _, exists := doc.Files[local]; exists {
			return false
		}
		doc.Files[local] = data
		delete(doc.Files, foreign)
	}
	return true
}
