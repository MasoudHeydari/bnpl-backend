//go:build development

package fakereply

import (
	"context"
	"fmt"
	"slices"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/dynamicpb"
)

var _ grpc.ClientConnInterface = (*Conn)(nil)

// Conn holds immutable compiled fixture rules and performs only unary calls.
type Conn struct {
	methods map[string]method
}

type method struct {
	rpc       protoreflect.MethodDescriptor
	rules     []rule
	otherwise result
}

type rule struct {
	match match
	reply result
}

type result struct {
	response []byte
	status   *status.Status
	simulate string
}

// Invoke implements the generated unary client's connection interface.
func (c *Conn) Invoke(
	ctx context.Context,
	name string,
	request any,
	reply any,
	_ ...grpc.CallOption,
) error {
	msg, ok := request.(proto.Message)
	if !ok {
		return status.Error(codes.InvalidArgument, "expected a protobuf request")
	}

	matched, chosen, err := c.selectResult(ctx, name, msg)
	if err != nil {
		return err
	}

	if chosen.simulate != "" {
		return status.Error(codes.FailedPrecondition, "stateful fixture requires the simulator")
	}

	out, ok := reply.(proto.Message)
	if !ok || !messageType(out, matched.rpc.Output()) {
		return status.Error(codes.Internal, "unexpected protobuf reply destination")
	}

	if err := proto.Unmarshal(chosen.response, out); err != nil {
		return status.Error(codes.Internal, "could not decode the fixture reply")
	}

	return nil
}

// Simulate selects a configured outcome for the owning adapter's state machine.
// It cannot turn a static reply into simulated state.
func (c *Conn) Simulate(ctx context.Context, name string, request proto.Message) (string, error) {
	_, chosen, err := c.selectResult(ctx, name, request)
	if err != nil {
		return "", err
	}

	if chosen.simulate == "" {
		return "", status.Error(codes.FailedPrecondition, "method does not configure a stateful outcome")
	}

	return chosen.simulate, nil
}

func (c *Conn) selectResult(
	ctx context.Context,
	name string,
	request proto.Message,
) (method, result, error) {
	if err := ctx.Err(); err != nil {
		return method{}, result{}, status.FromContextError(err).Err()
	}

	rpc, ok := c.methods[name]
	if !ok {
		return method{}, result{}, status.Error(codes.Unimplemented, "RPC is not in this fixture")
	}

	if !messageType(request, rpc.rpc.Input()) {
		return method{}, result{}, status.Error(codes.InvalidArgument, "unexpected protobuf request type")
	}

	selected := rpc.otherwise

	for _, rule := range rpc.rules {
		if rule.match.matches(request.ProtoReflect()) {
			selected = rule.reply

			break
		}
	}

	if err := ctx.Err(); err != nil {
		return method{}, result{}, status.FromContextError(err).Err()
	}

	if selected.status != nil {
		return method{}, result{}, selected.status.Err()
	}

	return rpc, selected, nil
}

func messageType(msg proto.Message, expected protoreflect.MessageDescriptor) bool {
	if msg == nil {
		return false
	}

	ref := msg.ProtoReflect()

	return ref.IsValid() && ref.Descriptor() == expected
}

// NewStream is intentionally unsupported: the configured contracts are unary.
func (*Conn) NewStream(
	ctx context.Context,
	_ *grpc.StreamDesc,
	_ string,
	_ ...grpc.CallOption,
) (grpc.ClientStream, error) {
	if err := ctx.Err(); err != nil {
		return nil, status.FromContextError(err).Err()
	}

	return nil, status.Error(codes.Unimplemented, "streaming is not supported by this fixture")
}

// ValidateResponses validates an adapter's additional startup invariants on
// private copies of its static replies; errors and simulations are skipped.
func (c *Conn) ValidateResponses(check func(method string, response proto.Message) error) error {
	const op = "fakereply.Conn.ValidateResponses"

	if check == nil {
		return fmt.Errorf("%s: validator is required", op)
	}

	names := make([]string, 0, len(c.methods))
	for name := range c.methods {
		names = append(names, name)
	}

	slices.Sort(names)

	for _, name := range names {
		rpc := c.methods[name]
		for index, rule := range rpc.rules {
			if err := validateResponse(name, rpc.rpc.Output(), rule.reply, check); err != nil {
				return fmt.Errorf("%s: %s rule %d: %w", op, name, index+1, err)
			}
		}

		if err := validateResponse(name, rpc.rpc.Output(), rpc.otherwise, check); err != nil {
			return fmt.Errorf("%s: %s otherwise: %w", op, name, err)
		}
	}

	return nil
}

func validateResponse(
	name string,
	desc protoreflect.MessageDescriptor,
	reply result,
	check func(method string, response proto.Message) error,
) error {
	const op = "fakereply.validateResponse"

	if reply.status != nil || reply.simulate != "" {
		return nil
	}

	msg := dynamicpb.NewMessage(desc)
	if err := proto.Unmarshal(reply.response, msg); err != nil {
		return fmt.Errorf("%s: could not read configured response", op)
	}

	return check(name, msg)
}
