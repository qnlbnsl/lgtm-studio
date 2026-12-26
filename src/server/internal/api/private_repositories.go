package api

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
)

// A project without a repository works in private folders, which share one row of the table of
// repositories. The website never sees that row: its calls address the project itself. This
// interceptor is the one place that keeps the rule, for every call of every service. It refuses a
// request that names such a row, as it refuses an identifier that names nothing, and it leaves the
// identifier out of every response.
type privateRepositories struct{ private PrivateRepositoriesFunc }

// PrivateRepositoriesFunc returns the identifiers among ids that belong to private folders.
type PrivateRepositoriesFunc func(ctx context.Context, ids []string) (map[string]bool, error)

var errUnknownRepository = errors.New("Studio does not know this repository.")

func (p privateRepositories) WrapUnary(next connect.UnaryFunc) connect.UnaryFunc {
	return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
		if err := p.refuse(ctx, req.Any()); err != nil {
			return nil, err
		}
		reply, err := next(ctx, req)
		if err != nil {
			return reply, err
		}
		message, ok := reply.Any().(proto.Message)
		if !ok {
			return reply, nil
		}
		hidden, err := p.hidden(ctx, message.ProtoReflect())
		if err != nil {
			return nil, err
		}
		if len(hidden) > 0 {
			// The handler made the response for this call, so it is changed in place.
			leaveOut(message.ProtoReflect(), hidden)
		}
		return reply, nil
	}
}

func (p privateRepositories) WrapStreamingClient(next connect.StreamingClientFunc) connect.StreamingClientFunc {
	return next
}

func (p privateRepositories) WrapStreamingHandler(next connect.StreamingHandlerFunc) connect.StreamingHandlerFunc {
	return func(ctx context.Context, conn connect.StreamingHandlerConn) error {
		return next(ctx, privateRepositoriesConn{conn, ctx, p})
	}
}

type privateRepositoriesConn struct {
	connect.StreamingHandlerConn
	ctx context.Context
	p   privateRepositories
}

func (c privateRepositoriesConn) Receive(message any) error {
	if err := c.StreamingHandlerConn.Receive(message); err != nil {
		return err
	}
	return c.p.refuse(c.ctx, message)
}

func (c privateRepositoriesConn) Send(message any) error {
	if m, ok := message.(proto.Message); ok {
		hidden, err := c.p.hidden(c.ctx, m.ProtoReflect())
		if err != nil {
			return err
		}
		if len(hidden) > 0 {
			// A watch can send one message to several pages, so its message stays as it is.
			m = proto.Clone(m)
			leaveOut(m.ProtoReflect(), hidden)
			message = m
		}
	}
	return c.StreamingHandlerConn.Send(message)
}

func (p privateRepositories) refuse(ctx context.Context, message any) error {
	m, ok := message.(proto.Message)
	if !ok {
		return nil
	}
	hidden, err := p.hidden(ctx, m.ProtoReflect())
	if err != nil {
		return err
	}
	if len(hidden) > 0 {
		return connect.NewError(connect.CodeNotFound, errUnknownRepository)
	}
	return nil
}

func (p privateRepositories) hidden(ctx context.Context, m protoreflect.Message) (map[string]bool, error) {
	var ids []string
	eachRepositoryField(m, func(m protoreflect.Message, field protoreflect.FieldDescriptor) {
		if !field.IsList() {
			ids = append(ids, m.Get(field).String())
			return
		}
		for i := range m.Get(field).List().Len() {
			ids = append(ids, m.Get(field).List().Get(i).String())
		}
	})
	if len(ids) == 0 {
		return nil, nil
	}
	slices.Sort(ids)
	hidden, err := p.private(ctx, slices.Compact(ids))
	if err != nil {
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("The repositories could not be read."))
	}
	return hidden, nil
}

func leaveOut(m protoreflect.Message, hidden map[string]bool) {
	eachRepositoryField(m, func(m protoreflect.Message, field protoreflect.FieldDescriptor) {
		if !field.IsList() {
			if hidden[m.Get(field).String()] {
				m.Clear(field)
			}
			return
		}
		list := m.Mutable(field).List()
		kept := 0
		for i := range list.Len() {
			if id := list.Get(i); !hidden[id.String()] {
				list.Set(kept, id)
				kept++
			}
		}
		list.Truncate(kept)
	})
}

// eachRepositoryField calls visit for each set field that holds the identifier of a repository, at
// any depth. The name of a field says what it holds, so a field of a later message is found too.
func eachRepositoryField(m protoreflect.Message, visit func(protoreflect.Message, protoreflect.FieldDescriptor)) {
	for _, field := range repositoryPaths(m.Descriptor()) {
		if !m.Has(field) {
			continue
		}
		value := m.Get(field)
		switch {
		case namesRepository(field):
			visit(m, field)
		case field.IsMap():
			value.Map().Range(func(_ protoreflect.MapKey, v protoreflect.Value) bool {
				eachRepositoryField(v.Message(), visit)
				return true
			})
		case field.IsList():
			for i := range value.List().Len() {
				eachRepositoryField(value.List().Get(i).Message(), visit)
			}
		default:
			eachRepositoryField(value.Message(), visit)
		}
	}
}

func namesRepository(field protoreflect.FieldDescriptor) bool {
	name := string(field.Name())
	return field.Kind() == protoreflect.StringKind && !field.IsMap() &&
		(name == "repository_id" || name == "repository_ids" || strings.HasSuffix(name, "_repository_id") || strings.HasSuffix(name, "_repository_ids"))
}

// repositoryFields holds the result of repositoryPaths for each kind of message.
var repositoryFields sync.Map

// repositoryPaths returns the fields of a message that name a repository or can lead to such a
// field, so that a large message without one is not walked.
func repositoryPaths(d protoreflect.MessageDescriptor) []protoreflect.FieldDescriptor {
	if known, ok := repositoryFields.Load(d.FullName()); ok {
		return known.([]protoreflect.FieldDescriptor)
	}
	paths := []protoreflect.FieldDescriptor{}
	for i := range d.Fields().Len() {
		field := d.Fields().Get(i)
		if namesRepository(field) || leadsToRepository(field, map[protoreflect.FullName]bool{}) {
			paths = append(paths, field)
		}
	}
	repositoryFields.Store(d.FullName(), paths)
	return paths
}

func leadsToRepository(field protoreflect.FieldDescriptor, seen map[protoreflect.FullName]bool) bool {
	d := field.Message()
	if field.IsMap() {
		d = field.MapValue().Message()
	}
	if d == nil || seen[d.FullName()] {
		return false
	}
	seen[d.FullName()] = true
	for i := range d.Fields().Len() {
		if f := d.Fields().Get(i); namesRepository(f) || leadsToRepository(f, seen) {
			return true
		}
	}
	return false
}
