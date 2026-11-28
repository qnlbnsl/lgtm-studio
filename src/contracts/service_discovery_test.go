package contracts_test

import (
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/descriptorpb"
	"google.golang.org/protobuf/types/dynamicpb"
)

// requireWebsiteFields checks consecutive tags and the full shape of each field, including presence.
func requireWebsiteFields(t *testing.T, msg protoreflect.Message, want []string) {
	t.Helper()
	fields := msg.Descriptor().Fields()
	if fields.Len() != len(want) {
		t.Errorf("%s has %d fields, want %d", msg.Descriptor().Name(), fields.Len(), len(want))
	}
	for i, expected := range want {
		tag := protoreflect.FieldNumber(i + 1)
		field := fields.ByNumber(tag)
		if field == nil {
			t.Errorf("%s has no field at tag %d, want %s", msg.Descriptor().Name(), tag, expected)
			continue
		}
		typ := field.Kind().String()
		if field.Message() != nil {
			typ = string(field.Message().FullName())
		}
		if field.Enum() != nil {
			typ = string(field.Enum().FullName())
		}
		got := string(field.Name()) + " " + typ
		if field.IsList() {
			got += " repeated"
		}
		if field.HasOptionalKeyword() {
			got += " optional"
		}
		if union := field.ContainingOneof(); union != nil && !union.IsSynthetic() {
			got += " oneof=" + string(union.Name())
		}
		if got != expected {
			t.Errorf("%s tag %d is %s, want %s", msg.Descriptor().Name(), tag, got, expected)
		}
	}
}

// oldWebsiteMessage builds a separate revision 1 descriptor from the pinned old fields.
func oldWebsiteMessage(t *testing.T, current protoreflect.Message, added protoreflect.FieldNumber) protoreflect.Message {
	t.Helper()
	msg := current.Descriptor()
	file := protodesc.ToFileDescriptorProto(msg.ParentFile())
	for _, m := range file.MessageType {
		if protoreflect.Name(m.GetName()) == msg.Name() {
			m.Field = slices.DeleteFunc(m.Field, func(fd *descriptorpb.FieldDescriptorProto) bool {
				return protoreflect.FieldNumber(fd.GetNumber()) == added
			})
		}
	}
	old, err := protodesc.NewFile(file, protoregistry.GlobalFiles)
	if err != nil {
		t.Fatalf("cannot construct the revision 1 descriptor: %v", err)
	}
	return dynamicpb.NewMessage(old.Messages().ByName(msg.Name()))
}

func decodeWebsiteBinary(t *testing.T, msg protoreflect.Message, wire []byte, discardUnknown bool) {
	t.Helper()
	if err := (proto.UnmarshalOptions{DiscardUnknown: discardUnknown}).Unmarshal(wire, msg.Interface()); err != nil {
		t.Fatalf("cannot decode %s: %v", msg.Descriptor().Name(), err)
	}
}

func encodeWebsiteBinary(t *testing.T, msg protoreflect.Message) []byte {
	t.Helper()
	wire, err := proto.Marshal(msg.Interface())
	if err != nil {
		t.Fatal(err)
	}
	return wire
}

func TestGetServerServiceDiscoveryIsAdditive(t *testing.T) {
	reply := newMessage(t, "lgtm.v1.GetServerResponse")
	requireWebsiteFields(t, reply, []string{
		"product string", "version string", "contract uint32", "sample bool", "signed_in bool", "services string repeated",
	})
	services := messageField(t, reply, "services")
	if services.Kind() != protoreflect.StringKind || !services.IsList() {
		t.Fatal("GetServerResponse.services must be a repeated string")
	}
	old := oldWebsiteMessage(t, reply, 6)
	oldValues := func(t *testing.T, msg protoreflect.Message, sample bool) {
		t.Helper()
		for _, item := range []struct {
			field string
			want  any
		}{{"product", "lgtm-studio"}, {"version", "0.9.0"}, {"contract", uint32(1)}, {"sample", sample}, {"signed_in", true}} {
			if got := msg.Get(messageField(t, msg, item.field)).Interface(); got != item.want {
				t.Errorf("%s = %v, want %v", item.field, got, item.want)
			}
		}
	}

	oldWire := wireBytes(nil, 1, []byte("lgtm-studio"))
	oldWire = wireBytes(oldWire, 2, []byte("0.9.0"))
	oldWire = wireUint(wireUint(oldWire, 3, 1), 5, 1)
	for _, sample := range []bool{false, true} {
		t.Run(fmt.Sprintf("sample=%t", sample), func(t *testing.T) {
			binary := slices.Clone(oldWire)
			if sample {
				binary = wireUint(binary, 4, 1)
			}
			got := reply.New()
			decodeWebsiteBinary(t, got, binary, false)
			oldValues(t, got, sample)
			if got.Get(services).List().Len() != 0 || len(got.GetUnknown()) != 0 {
				t.Error("an old binary reply must advertise no services")
			}

			for _, list := range []string{"", `,"services":[]`} {
				payload := fmt.Sprintf(`{"product":"lgtm-studio","version":"0.9.0","contract":1,"sample":%t,"signedIn":true%s}`, sample, list)
				got := reply.New()
				if err := protojson.Unmarshal([]byte(payload), got.Interface()); err != nil {
					t.Fatal(err)
				}
				oldValues(t, got, sample)
				if got.Get(services).List().Len() != 0 {
					t.Error("an old or empty JSON reply must advertise no services")
				}
			}
		})
	}

	service, err := protoregistry.GlobalFiles.FindDescriptorByName("lgtm.v1.ProjectService")
	if err != nil {
		t.Fatal("ProjectService is missing from the discovery contract")
	}
	const advertised = "lgtm.v1.ProjectService"
	if _, ok := service.(protoreflect.ServiceDescriptor); !ok || string(service.FullName()) != advertised {
		t.Fatalf("the advertisement must name the service %s, got %s", advertised, service.FullName())
	}
	decodeWebsiteBinary(t, reply, oldWire, false)
	reply.Mutable(services).List().Append(protoreflect.ValueOfString(string(service.FullName())))
	decoded := wireRoundTrip(t, reply)
	list := decoded.Get(services).List()
	if list.Len() != 1 || list.Get(0).String() != advertised {
		t.Errorf("a real server must advertise %s as its sole service in this fixture", advertised)
	}
	oldValues(t, decoded, false)
	decodeWebsiteBinary(t, old, encodeWebsiteBinary(t, decoded), true)
	oldValues(t, old, false)

	raw, err := os.ReadFile("proto/lgtm/v1/session.proto")
	if err != nil {
		t.Fatal(err)
	}
	comment := normalize(commentBefore(t, strings.Split(string(raw), "\n"), "repeated string services"))
	namePattern := `(^|[^A-Za-z0-9_./])` + regexp.QuoteMeta(advertised) + `([.?!]?(\s|$)|[^A-Za-z0-9_./])`
	if !regexp.MustCompile(namePattern).MatchString(comment) {
		t.Errorf("GetServerResponse.services must document the case-sensitive advertisement %s", advertised)
	}
	requireWrittenRules(t, "GetServerResponse.services", comment, [][2]string{
		{"service names are case-sensitive and fully qualified", `case-sensitive[^.]*fully qualified|fully qualified[^.]*case-sensitive`},
		{"service names omit slashes and method suffixes", `(no|without)[^.]*slash[^.]*method suffix`},
		{"empty or omitted lists advertise no opt-in service", `empty or omitted[^.]*no opt-in service|omitted or empty[^.]*no opt-in service`},
		{"unknown entries are ignored", `unknown entr[^.]*ignor|ignor[^.]*unknown entr`},
		{"sample mode stays selected for sample=true", `sample\s*=\s*true[^.]*sample (mode|behavior)`},
	})
}

func TestClientHistoryRecoveryIsAdditive(t *testing.T) {
	client := newMessage(t, "lgtm.v1.Client")
	requireWebsiteFields(t, client, []string{
		"id string", "name string", "state lgtm.v1.ClientState", "hosts_server bool", "address string",
		"workspace string", "os string", "version string", "agent_limit uint32", "cores uint32", "memory_gigabytes uint32",
		"cpu_percent uint32 optional", "memory_percent uint32 optional", "last_seen google.protobuf.Timestamp",
		"connected_at google.protobuf.Timestamp", "harnesses_scanned bool", "harnesses lgtm.v1.InstalledHarness repeated",
		"token_id string", "event_history_needs_recovery bool", "failed_requests lgtm.v1.FailedClientRequest repeated",
	})
	flag := messageField(t, client, "event_history_needs_recovery")
	if flag.Kind() != protoreflect.BoolKind || flag.IsList() {
		t.Fatal("Client.event_history_needs_recovery must be a singular bool")
	}
	old := oldWebsiteMessage(t, client, 19)
	const oldJSON = `{
		"id":"0193a2b4-0000-7000-8000-000000000001","name":"machine",
		"state":"CLIENT_STATE_WAITING_FOR_APPROVAL","hostsServer":true,"address":"127.0.0.1",
		"workspace":"~/work","os":"Linux","version":"0.9.0","agentLimit":4,"cores":8,"memoryGigabytes":32,
		"cpuPercent":0,"memoryPercent":87,"lastSeen":"2026-11-27T02:03:04Z","connectedAt":"2026-11-27T02:00:00Z",
		"harnessesScanned":true,"harnesses":[{"harness":"codex","version":"1.0"}],
		"tokenId":"0193a2b4-0000-7000-8000-000000000002"
	}`
	if err := protojson.Unmarshal([]byte(oldJSON), old.Interface()); err != nil {
		t.Fatal(err)
	}
	decodeWebsiteBinary(t, client, encodeWebsiteBinary(t, old), false)
	if client.Get(flag).Bool() || client.Has(flag) || len(client.GetUnknown()) != 0 {
		t.Error("an old Client must decode with a false recovery flag")
	}
	client.Set(flag, protoreflect.ValueOfBool(true))

	for _, arm := range []string{"all", "saved"} {
		t.Run(arm, func(t *testing.T) {
			watch := fixtureMessage(t, "lgtm.v1.WatchClientsResponse", "position: {value: 11}")
			change := messageField(t, watch, arm)
			if arm == "all" {
				snapshot := watch.Mutable(change).Message()
				snapshot.Mutable(messageField(t, snapshot, "clients")).List().Append(protoreflect.ValueOfMessage(client))
			} else {
				watch.Set(change, protoreflect.ValueOfMessage(client))
			}
			record := requiredMessage(t, wireRoundTrip(t, watch), arm)
			if arm == "all" {
				list := record.Get(messageField(t, record, "clients")).List()
				if list.Len() != 1 {
					t.Fatalf("the Machines snapshot has %d clients, want 1", list.Len())
				}
				record = list.Get(0).Message()
			}
			if !record.Get(flag).Bool() {
				t.Error("the Machines watch lost the true recovery flag")
			}
			oldRecord := old.New()
			decodeWebsiteBinary(t, oldRecord, encodeWebsiteBinary(t, record), true)
			if !proto.Equal(old.Interface(), oldRecord.Interface()) {
				t.Errorf("the revision 1 descriptor lost existing values from the %s watch record", arm)
			}
		})
	}

	raw, err := os.ReadFile("proto/lgtm/v1/clients.proto")
	if err != nil {
		t.Fatal(err)
	}
	comment := normalize(commentBefore(t, strings.Split(string(raw), "\n"), "bool event_history_needs_recovery"))
	requireWrittenRules(t, "Client.event_history_needs_recovery", comment, [][2]string{
		{"refusal behind the committed mark sets the flag",
			`refus[^.]*admission[^.]*history[^.]*behind[^.]*committed mark|admission[^.]*refus[^.]*behind[^.]*committed mark`},
		{"only a later successful ready admission or removal clears the flag",
			`(clear|clears)[^.]*only[^.]*later successful[^.]*admission[^.]*ready[^.]*remov|only[^.]*later successful[^.]*admission[^.]*ready[^.]*remov[^.]*clear`},
		{"traffic from a previously admitted stream never clears the flag",
			`(previously admitted|incumbent|admitted before)[^.]*stream[^.]*(never|cannot|does not) clear|stream[^.]*(previously admitted|admitted before)[^.]*(never|cannot|does not) clear`},
	})
}

func TestClientFailedRequestsAreAdditive(t *testing.T) {
	client := newMessage(t, "lgtm.v1.Client")
	requests := messageField(t, client, "failed_requests")
	if requests.Number() != 20 || !requests.IsList() || requests.Message() == nil ||
		requests.Message().FullName() != "lgtm.v1.FailedClientRequest" {
		t.Fatal("Client.failed_requests must be a repeated lgtm.v1.FailedClientRequest at tag 20")
	}
	if got := client.Get(requests).List().Len(); got != 0 {
		t.Errorf("a default Client has %d failed requests, want zero", got)
	}
	warning := messageField(t, client, "event_history_needs_recovery")
	if warning.Number() != 19 || warning.Kind() != protoreflect.BoolKind || warning.IsList() || warning.HasPresence() {
		t.Error("Client.event_history_needs_recovery must still be a singular bool at tag 19")
	}

	entry := dynamicpb.NewMessage(requests.Message())
	requireWebsiteFields(t, entry, []string{
		"id string", "kind lgtm.v1.FailedClientRequestKind", "failed_at google.protobuf.Timestamp",
	})
	kind := messageField(t, entry, "kind").Enum()
	if kind == nil {
		t.Fatal("FailedClientRequest.kind must be an enum")
	}
	kinds := []protoreflect.Name{
		"FAILED_CLIENT_REQUEST_KIND_UNSPECIFIED",
		"FAILED_CLIENT_REQUEST_KIND_SCAN_HARNESSES",
		"FAILED_CLIENT_REQUEST_KIND_RESTART",
	}
	if got := kind.Values().Len(); got != len(kinds) {
		t.Errorf("FailedClientRequestKind has %d values, want %d", got, len(kinds))
	}
	for i, name := range kinds {
		value := kind.Values().ByName(name)
		if value == nil || value.Number() != protoreflect.EnumNumber(i) {
			t.Errorf("FailedClientRequestKind.%s must have number %d", name, i)
		}
	}

	for _, fixture := range failedRequestWatchFixtures(t) {
		t.Run(fixture.arm, func(t *testing.T) {
			wireRoundTrip(t, fixture.watch)
		})
	}

	raw, err := os.ReadFile("proto/lgtm/v1/clients.proto")
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(string(raw), "\n")
	field := normalize(commentBefore(t, lines, "repeated FailedClientRequest failed_requests"))
	watch := normalize(commentBefore(t, lines, "rpc WatchClients("))
	requireWrittenRules(t, "Client.failed_requests and WatchClients", field+" "+watch, [][2]string{
		{"only person-requested scans and restarts settled as history_restored enter the list",
			`(person.requested|requested by (a person|the owner))[^.]*scan[^.]*restart[^.]*(ended|settled|failed)[^.]*history_restored|scan[^.]*restart[^.]*requested by (a person|the owner)[^.]*(ended|settled|failed)[^.]*history_restored`},
		{"the server derives entries from its command records",
			`server[^.]*(deriv|project|build)[^.]*entr[^.]*command records`},
		{"an entry carries its command identifier, kind and recorded server failure time",
			`command (id|identifier)[^.]*kind[^.]*server[^.]*recorded[^.]*failure time|command (id|identifier)[^.]*kind[^.]*failure time[^.]*recorded[^.]*server`},
		{"only a same-kind command stored for that machine after the failure hides its entry early",
			`(same-kind command|command of the same kind)[^.]*stored[^.]*machine[^.]*after[^.]*failure[^.]*(hide|remov)|(?:hide|remov)[^.]*(same-kind command|command of the same kind)[^.]*stor[^.]*machine[^.]*after[^.]*failure`},
		{"machine write order decides equal recorded times",
			`machine[^.]*write order[^.]*equal[^.]*times|equal[^.]*times[^.]*machine[^.]*write order`},
		{"a same-kind command already queued at the failure leaves the entry visible",
			`(same-kind command|command of the same kind)[^.]*already queued[^.]*fail[^.]*((leaves|keeps)[^.]*visible|does not hide)`},
	})
	requireWrittenRules(t, "ClientService.WatchClients", watch, [][2]string{
		{"WatchClients publishes an entry when it arrives and when it expires at ten minutes",
			`(publish|send)[^.]*arriv[^.]*expir[^.]*(ten|10) minutes|(publish|send)[^.]*arriv[^.]*(ten|10) minutes[^.]*expir`},
		{"machine removal uses the existing removed arm", `machine removal[^.]*removed(_id| arm)|removed(_id| arm)[^.]*machine removal`},
	})

	generated, err := os.ReadFile("gen/go/lgtm/v1/lgtmv1connect/clients.connect.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"ClientServiceClient", "ClientServiceHandler"} {
		_, body, ok := strings.Cut(string(generated), "type "+name+" interface {\n")
		if !ok {
			t.Errorf("the generated Go Connect file has no %s interface", name)
			continue
		}
		body, _, _ = strings.Cut(body, "\n}")
		comment := normalize(commentBefore(t, strings.Split(body, "\n"), "WatchClients("))
		if comment != watch {
			t.Errorf("the generated %s.WatchClients comment differs from clients.proto", name)
		}
	}
}

func TestClientFailedRequestsKeepTheirWatchJSONNames(t *testing.T) {
	const requests = `"failedRequests":[
		{"id":"0193a2b4-0000-7000-8000-000000000001","kind":"FAILED_CLIENT_REQUEST_KIND_SCAN_HARNESSES","failedAt":"2027-01-15T08:00:00.123Z"},
		{"id":"0193a2b4-0000-7000-8000-000000000002","kind":"FAILED_CLIENT_REQUEST_KIND_RESTART","failedAt":"2027-01-15T08:01:00Z"}
	]`
	for _, fixture := range failedRequestWatchFixtures(t) {
		t.Run(fixture.arm, func(t *testing.T) {
			raw, err := protojson.Marshal(fixture.watch.Interface())
			if err != nil {
				t.Fatal(err)
			}
			wantJSON := `{"saved":{` + requests + `},"position":{"value":"11"}}`
			if fixture.arm == "all" {
				wantJSON = `{"all":{"clients":[{` + requests + `}]},"position":{"value":"11"}}`
			}
			var got, want map[string]any
			if err := json.Unmarshal(raw, &got); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal([]byte(wantJSON), &want); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("the %s watch JSON has unexpected keys, request kinds, identifiers or timestamps", fixture.arm)
			}
			decoded := fixture.watch.New()
			if err := protojson.Unmarshal(raw, decoded.Interface()); err != nil {
				t.Fatal(err)
			}
			if !proto.Equal(fixture.watch.Interface(), decoded.Interface()) {
				t.Errorf("the %s watch changed on a JSON round trip", fixture.arm)
			}
		})
	}
}

type failedRequestWatchFixture struct {
	arm   string
	watch protoreflect.Message
}

func failedRequestWatchFixtures(t *testing.T) []failedRequestWatchFixture {
	t.Helper()
	messageField(t, newMessage(t, "lgtm.v1.Client"), "failed_requests")
	client := fixtureMessage(t, "lgtm.v1.Client", `
		failed_requests: {
			id: "0193a2b4-0000-7000-8000-000000000001"
			kind: FAILED_CLIENT_REQUEST_KIND_SCAN_HARNESSES
			failed_at: {seconds: 1800000000 nanos: 123000000}
		}
		failed_requests: {
			id: "0193a2b4-0000-7000-8000-000000000002"
			kind: FAILED_CLIENT_REQUEST_KIND_RESTART
			failed_at: {seconds: 1800000060}
		}
	`)
	var fixtures []failedRequestWatchFixture
	for _, arm := range []string{"all", "saved"} {
		watch := fixtureMessage(t, "lgtm.v1.WatchClientsResponse", "position: {value: 11}")
		change := messageField(t, watch, arm)
		if arm == "all" {
			snapshot := watch.Mutable(change).Message()
			snapshot.Mutable(messageField(t, snapshot, "clients")).List().Append(protoreflect.ValueOfMessage(client))
		} else {
			watch.Set(change, protoreflect.ValueOfMessage(client))
		}
		fixtures = append(fixtures, failedRequestWatchFixture{arm: arm, watch: watch})
	}
	return fixtures
}
