package provider

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"

	"github.com/rws-io/terraform-provider-rws/internal/client"
)

// session is what the resources of one plan or one apply share.
type session struct {
	*client.Client
	mu    sync.Mutex
	given map[string]string // a static address: the VM that the files put it on
}

// give notes that the files put an address on a VM, and answers another VM that they put it on too.
func (s *session) give(address, vm string) (other string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if had, ok := s.given[address]; ok && had != vm {
		return had
	}
	if s.given == nil {
		s.given = map[string]string{}
	}
	s.given[address] = vm
	return ""
}

var featureNames = map[string]string{
	client.FeaturePublicAddresses: "public addresses",
	client.FeatureSecurityGroups:  "security groups",
	client.FeatureBuckets:         "buckets",
}

// lacks says that the site does not have what the files ask for; empty when it has.
func (s *session) lacks(ctx context.Context, feature string) (summary, text string, err error) {
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	ok, err := s.HasFeature(ctx, feature)
	if ok || err != nil {
		return "", "", err
	}
	return "This site has no " + featureNames[feature], "The RWS site that the access key is of does not have them, or not yet. " +
		"The data source rws_tenant lists what a site has, in features.", nil
}

// needs warns in a plan, which may be a destroy's, and refuses in an apply.
func (s *session) needs(ctx context.Context, feature string, refuse bool, diags *diag.Diagnostics) {
	switch summary, text, err := s.lacks(ctx, feature); {
	case err != nil:
		say(diags, "Whether this site has "+featureNames[feature]+" cannot be read", err)
	case summary == "":
	case refuse:
		diags.AddError(summary, text)
	default:
		diags.AddWarning(summary, "An apply will refuse this. "+text)
	}
}

// follow waits for a change that was asked for; nil is one that was not needed. An unconfirmed one is done, with a
// warning.
func (s *session) follow(ctx context.Context, what string, ch *client.Change, err error, diags *diag.Diagnostics) error {
	if err == nil && ch != nil {
		err = s.Wait(ctx, ch)
	}
	if client.HasCode(err, client.CodeUnconfirmed) {
		diags.AddWarning(what+": done, but it may not work everywhere yet",
			"RWS has it and keeps it, but one of the site's routers did not confirm it: "+err.Error())
		return nil
	}
	return err
}

// errNotOurs: the name was taken by another after the create was accepted. That one is never touched.
var errNotOurs = errors.New("the one of this name is not the one that was asked for here")

// settle looks at the create of an apply that stopped early, and with wait waits for its end. Until RWS has it
// written down, it says that the thing is not found, and a removal asked for then would leave it behind.
func (s *session) settle(ctx context.Context, p privateGetter, wait bool) (running bool, err error) {
	id := getPrivate[client.ID](ctx, p, privateChange)
	if id == "" {
		return false, nil
	}
	ch, err := s.Change(ctx, id)
	if err == nil && ch.State == client.StateRunning && !wait {
		return true, nil
	}
	if err == nil {
		err = s.Wait(ctx, ch)
	}
	switch {
	case errors.As(err, new(*client.ChangeError)) && client.HasCode(err, client.CodeTaken):
		return false, errNotOurs
	case errors.As(err, new(*client.ChangeError)), client.HasCode(err, client.CodeNotFound):
		return false, nil // how it went is seen at the thing itself
	}
	return false, err
}

// remove asks for a removal and waits for it. What is gone already is no error.
func (s *session) remove(ctx context.Context, limit time.Duration, what string, p privateGetter,
	ask func(context.Context) (*client.Change, error), diags *diag.Diagnostics) {
	unlock, err := s.Lock(ctx)
	if err == nil {
		defer unlock()
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, limit)
		defer cancel()
		if _, err = s.settle(ctx, p, true); errors.Is(err, errNotOurs) {
			return // there is nothing of ours
		}
		if err == nil {
			var ch *client.Change
			ch, err = ask(ctx)
			err = s.follow(ctx, what+", removed", ch, err, diags)
		}
	}
	if err != nil && !client.HasCode(err, client.CodeNotFound) {
		say(diags, what+" was not removed", err)
	}
}

// making is how all but a VM and a bucket's key is made.
type making struct {
	kind, typ, name string // "public address", "rws_public_address"
	ask             func(context.Context) (*client.Change, error)
	begun           any                                // the state from when it is accepted
	read            func(context.Context) (any, error) // the state once it is there
	// whether an unconfirmed one may be not done at all, as a bucket: read then says whether it is
	unsure bool
	keeps  bool          // whether one that is there is kept although its change failed, as an image: made anew it costs more
	limit  time.Duration // zero: createTimeout
}

func (s *session) create(ctx context.Context, m making, resp *resource.CreateResponse) {
	what := "The " + m.kind + " " + m.name
	summary := what + " was not made"
	unlock, err := s.Lock(ctx)
	if err != nil {
		say(&resp.Diagnostics, summary, err)
		return
	}
	defer unlock()
	asked := ctx
	if m.limit == 0 {
		m.limit = createTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, m.limit)
	defer cancel()

	ch, err := m.ask(ctx)
	if err != nil && !client.HasCode(err, client.CodeUnconfirmed) {
		say(&resp.Diagnostics, summary, takenOrLost(err, m.kind, m.typ, m.name))
		return
	}
	// It is accepted, so it is in the state from now on, whatever comes.
	resp.Diagnostics.Append(resp.State.Set(ctx, m.begun)...)
	if ch != nil {
		resp.Diagnostics.Append(setPrivate(ctx, resp.Private, privateChange, ch.ID)...)
	}
	if m.unsure {
		if err == nil {
			err = s.Wait(ctx, ch)
		}
	} else {
		err = s.follow(ctx, what, ch, err, &resp.Diagnostics)
	}
	failed := errors.As(err, new(*client.ChangeError))
	if failed && client.HasCode(err, client.CodeTaken) {
		resp.State.RemoveResource(ctx) // it is another's
		say(&resp.Diagnostics, summary, err)
		return
	}
	if err == nil || failed {
		state, readErr := m.read(ctx)
		if failed && client.HasCode(readErr, client.CodeNotFound) {
			resp.State.RemoveResource(ctx) // it failed and left nothing
			say(&resp.Diagnostics, summary, err)
			return
		}
		if readErr == nil && m.unsure && client.HasCode(err, client.CodeUnconfirmed) {
			err = nil // it is there, and as asked
		}
		if readErr == nil && m.keeps && failed && err != nil {
			resp.Diagnostics.AddWarning(what+" is there, but not all went well", err.Error())
			err = nil
		}
		if readErr == nil {
			resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
			resp.Diagnostics.Append(setPrivate(ctx, resp.Private, privateChange, "")...)
		} else if err == nil {
			err = readErr
		}
	}
	switch {
	case err == nil:
	case asked.Err() != nil:
		stillMaking(what, &resp.Diagnostics)
	case m.keeps:
		resp.Diagnostics.AddWarning(what+": how it ended was not seen", err.Error()+"\n\nRWS may go on with it, and it is in the state. "+
			"Plan again to see how it is: when it was not made, the plan makes it.")
	default:
		say(&resp.Diagnostics, what+" was not made as asked", fmt.Errorf("%w%s", err, untaint))
	}
}

const untaint = "\n\nIt is in the state, marked to be made anew. If it is well after all, keep it with tofu untaint."

// stillMaking is a warning: an error would have the next apply make it anew.
func stillMaking(what string, diags *diag.Diagnostics) {
	diags.AddWarning(what+" was still being made",
		"The apply was interrupted. RWS goes on with it, and it is in the state: plan again to see how it is.")
}

// takenOrLost says what to do about a create that was refused for its name, or that got no answer.
func takenOrLost(err error, kind, typ, name string) error {
	switch {
	case client.HasCode(err, client.CodeTaken):
		return fmt.Errorf("%w\n\nIf it is the %s meant here, take it over: tofu import %s.<label> %s", err, kind, typ, name)
	case client.MaybeDone(err):
		return fmt.Errorf("%w\n\nIt may have been made all the same. If the next apply says the name is taken, "+
			"look at it in the RWS console and take it over with tofu import", err)
	}
	return err
}

// look reads a thing for a refresh. It answers nil when it is gone, or the state is to stay as it is.
func look[T any](ctx context.Context, s *session, what string, req resource.ReadRequest, resp *resource.ReadResponse,
	get func(context.Context) (*T, error)) *T {
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	making, err := s.settle(ctx, req.Private, false)
	if errors.Is(err, errNotOurs) {
		resp.State.RemoveResource(ctx)
		return nil
	}
	var v *T
	if err == nil {
		v, err = get(ctx)
	}
	if client.HasCode(err, client.CodeNotFound) {
		if !making { // else it may not be there yet
			resp.State.RemoveResource(ctx)
		}
		return nil
	}
	if err != nil {
		say(&resp.Diagnostics, what+" cannot be read", err)
		return nil
	}
	if !making && getPrivate[client.ID](ctx, req.Private, privateChange) != "" {
		resp.Diagnostics.Append(setPrivate(ctx, resp.Private, privateChange, "")...)
	}
	return v
}
