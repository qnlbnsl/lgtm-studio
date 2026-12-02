package runner

import (
	"encoding/binary"
	"errors"
	"io"
	"time"

	keeperv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/keeper/v1"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
)

const (
	// KeeperRole is the role of the client program that keeps one agent's session. The client
	// starts it for every agent, and it outlives the client process.
	KeeperRole = "agent-keeper"
	// EndAgentsRole is the role that ends every agent of the machine, for the removal of the client.
	EndAgentsRole = "end-agents"

	// keeperProtocolVersion is the version of the keeper protocol that this program speaks.
	keeperProtocolVersion = 1
	// keeperFrameLimit bounds one encoded frame, like every message of the link.
	keeperFrameLimit = 64 << 10
	// keeperReportBytes bounds the reports that a keeper holds for a client.
	keeperReportBytes = 16 << 20
	// keeperClientWait is how long a keeper waits without any client before it ends its agent.
	keeperClientWait = time.Hour
	// keeperSocketName is the keeper's socket in its socket folder.
	keeperSocketName = "k.sock"
	// keeperToolsSocketName is the socket of the agent's tools in the keeper's socket folder.
	keeperToolsSocketName = "t.sock"
	// keeperSocketPrefix begins the name of a keeper's socket folder. The folder is short and
	// private, because a socket's path holds at most 104 bytes on macOS and 108 bytes on Linux.
	keeperSocketPrefix = "lgtm-k"
	// keeperSecretBytes is the size of the secret that proves a client to a keeper.
	keeperSecretBytes = 32
)

var errKeeperFrame = errors.New("runner: a keeper frame is invalid")

// writeKeeperFrame writes one frame: a 4-byte big-endian length and the encoded frame.
func writeKeeperFrame(w io.Writer, frame *keeperv1.KeeperFrame) error {
	data, err := proto.Marshal(frame)
	if err != nil || len(data) > keeperFrameLimit {
		return errKeeperFrame
	}
	buffer := make([]byte, 4+len(data))
	binary.BigEndian.PutUint32(buffer, uint32(len(data)))
	copy(buffer[4:], data)
	_, err = w.Write(buffer)
	return err
}

// readKeeperFrame reads one frame. A length above the limit is refused before the body is read.
func readKeeperFrame(r io.Reader) (*keeperv1.KeeperFrame, error) {
	var header [4]byte
	if _, err := io.ReadFull(r, header[:]); err != nil {
		return nil, err
	}
	size := binary.BigEndian.Uint32(header[:])
	if size > keeperFrameLimit {
		return nil, errKeeperFrame
	}
	data := make([]byte, size)
	if _, err := io.ReadFull(r, data); err != nil {
		return nil, err
	}
	frame := &keeperv1.KeeperFrame{}
	if proto.Unmarshal(data, frame) != nil || frame.GetFrame() == nil {
		return nil, errKeeperFrame
	}
	return frame, nil
}

// keeperReport turns a report of the keeper's session into a keeper report. It returns nil for an
// event that the keeper protocol does not carry as a report.
func keeperReport(sequence uint64, event *linkv1.Event) *keeperv1.Report {
	report := &keeperv1.Report{Sequence: sequence}
	if !moveOneof(event.ProtoReflect(), "report", report.ProtoReflect(), "report") {
		return nil
	}
	return report
}

// keeperEvent turns a keeper report into an event of the link with the client's own run. It returns
// nil for a report that the link does not carry.
func keeperEvent(report *keeperv1.Report, run string) *linkv1.Event {
	event := &linkv1.Event{}
	if !moveOneof(report.ProtoReflect(), "report", event.ProtoReflect(), "report") {
		return nil
	}
	body := event.ProtoReflect()
	if field := body.WhichOneof(body.Descriptor().Oneofs().ByName("report")); field != nil {
		setRunID(body.Get(field).Message(), run)
	}
	return event
}

// moveOneof copies the message held by one oneof into the field of another oneof that holds the
// same message type. Both oneofs hold only distinct message types.
func moveOneof(from protoreflect.Message, fromName protoreflect.Name, to protoreflect.Message, toName protoreflect.Name) bool {
	fromOneof, toOneof := from.Descriptor().Oneofs().ByName(fromName), to.Descriptor().Oneofs().ByName(toName)
	if fromOneof == nil || toOneof == nil {
		return false
	}
	field := from.WhichOneof(fromOneof)
	if field == nil || field.Message() == nil {
		return false
	}
	fields := toOneof.Fields()
	for i := range fields.Len() {
		target := fields.Get(i)
		if target.Message() != nil && target.Message().FullName() == field.Message().FullName() {
			to.Set(target, protoreflect.ValueOfMessage(proto.Clone(from.Get(field).Message().Interface()).ProtoReflect()))
			return true
		}
	}
	return false
}

// setRunID sets the field run_id of a report, when the report has one.
func setRunID(report protoreflect.Message, run string) {
	field := report.Descriptor().Fields().ByName("run_id")
	if field != nil && field.Kind() == protoreflect.StringKind && field.Cardinality() != protoreflect.Repeated {
		report.Set(field, protoreflect.ValueOfString(run))
	}
}
