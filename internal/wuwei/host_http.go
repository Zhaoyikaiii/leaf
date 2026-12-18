package wuwei

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	"wuwei.local/app/internal/hostclient"
	hostv1 "wuwei.local/app/internal/hostpb/wuwei/host/v1"
)

var hostJSON = protojson.MarshalOptions{UseProtoNames: true, EmitUnpopulated: false}

func hostError(w http.ResponseWriter, err error) {
	code := http.StatusBadGateway
	switch status.Code(err) {
	case codes.InvalidArgument, codes.OutOfRange:
		code = http.StatusBadRequest
	case codes.NotFound:
		code = http.StatusNotFound
	case codes.AlreadyExists, codes.FailedPrecondition, codes.Aborted:
		code = http.StatusConflict
	case codes.PermissionDenied, codes.Unauthenticated:
		code = http.StatusForbidden
	case codes.ResourceExhausted:
		code = http.StatusTooManyRequests
	case codes.Canceled, codes.DeadlineExceeded:
		code = http.StatusRequestTimeout
	case codes.Unavailable:
		code = http.StatusServiceUnavailable
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		code = http.StatusRequestTimeout
	}
	apiError(w, code, err)
}

func hostResult(w http.ResponseWriter, code int, msg proto.Message, err error) {
	if err != nil {
		hostError(w, err)
		return
	}
	if msg == nil {
		writeJSON(w, code, map[string]bool{"ok": true})
		return
	}
	data, err := hostJSON.Marshal(msg)
	if err != nil {
		apiError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, code, json.RawMessage(data))
}

// Use Wuwei's usual body limit and single-value check, then let protojson
// validate field names, enum values and nested protobuf messages.
func (h *libraryHost) hostRequest(w http.ResponseWriter, r *http.Request, msg proto.Message) *hostclient.Client {
	if msg != nil {
		var raw json.RawMessage
		if !agentBody.decode(w, r, &raw) {
			return nil
		}
		if err := protojson.Unmarshal(raw, msg); err != nil {
			apiError(w, http.StatusBadRequest, err)
			return nil
		}
	}
	c, err := h.ensureAgent().HostClient(r.Context())
	if err != nil {
		apiError(w, http.StatusServiceUnavailable, fmt.Errorf("wuwei-hostd unavailable: %w", err))
		return nil
	}
	return c
}

func hostFlag(value string) bool {
	return value == "1" || strings.EqualFold(value, "true")
}

func (h *libraryHost) hostRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/host/info", func(w http.ResponseWriter, r *http.Request) {
		if c := h.hostRequest(w, r, nil); c != nil {
			info, err := c.GetHostInfo(r.Context())
			hostResult(w, http.StatusOK, info, err)
		}
	})
	mux.HandleFunc("GET /api/host/machines", func(w http.ResponseWriter, r *http.Request) {
		if c := h.hostRequest(w, r, nil); c != nil {
			machines, err := c.ListMachines(r.Context())
			if err != nil {
				hostError(w, err)
				return
			}
			if machines == nil {
				machines = []*hostv1.MachineInfo{}
			}
			writeJSON(w, http.StatusOK, machines)
		}
	})
	mux.HandleFunc("POST /api/host/machines/add", func(w http.ResponseWriter, r *http.Request) {
		var req hostv1.AddMachineRequest
		if c := h.hostRequest(w, r, &req); c != nil {
			machine, err := c.AddMachine(r.Context(), &req)
			hostResult(w, http.StatusCreated, machine, err)
		}
	})
	mux.HandleFunc("POST /api/host/machines/connect", func(w http.ResponseWriter, r *http.Request) {
		var req hostv1.ConnectMachineRequest
		if c := h.hostRequest(w, r, &req); c != nil {
			machine, err := c.ConnectMachine(r.Context(), req.Name)
			hostResult(w, http.StatusOK, machine, err)
		}
	})
	mux.HandleFunc("POST /api/host/machines/remove", func(w http.ResponseWriter, r *http.Request) {
		var req hostv1.RemoveMachineRequest
		if c := h.hostRequest(w, r, &req); c != nil {
			hostResult(w, http.StatusOK, nil, c.RemoveMachine(r.Context(), req.Name))
		}
	})
	mux.HandleFunc("GET /api/host/agents", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		req := &hostv1.ListAgentsRequest{
			Machine: q.Get("machine"), VaultRoot: cmp.Or(strings.TrimSpace(q.Get("root")), h.activeRoot()),
			GroupId: q.Get("group"), IncludeUnmanaged: hostFlag(q.Get("unmanaged")), IncludeFinished: hostFlag(q.Get("finished")),
		}
		if c := h.hostRequest(w, r, nil); c != nil {
			agents, err := c.ListAgents(r.Context(), req)
			hostResult(w, http.StatusOK, agents, err)
		}
	})
	mux.HandleFunc("POST /api/host/agents/spawn", h.hostSpawn)
	mux.HandleFunc("POST /api/host/agents/kill", func(w http.ResponseWriter, r *http.Request) {
		var req hostv1.KillAgentRequest
		if c := h.hostRequest(w, r, &req); c != nil {
			hostResult(w, http.StatusOK, nil, c.KillAgent(r.Context(), req.AgentId))
		}
	})
	mux.HandleFunc("POST /api/host/prompt", func(w http.ResponseWriter, r *http.Request) {
		var req hostv1.SendPromptRequest
		if c := h.hostRequest(w, r, &req); c != nil {
			res, err := c.SendPrompt(r.Context(), &req)
			hostResult(w, http.StatusOK, res, err)
		}
	})
	mux.HandleFunc("POST /api/host/permission", func(w http.ResponseWriter, r *http.Request) {
		var req hostv1.RespondPermissionRequest
		if c := h.hostRequest(w, r, &req); c != nil {
			hostResult(w, http.StatusOK, nil, c.RespondPermission(r.Context(), &req))
		}
	})
	mux.HandleFunc("GET /api/host/events", h.hostEvents)
	mux.HandleFunc("POST /api/host/hook", func(w http.ResponseWriter, r *http.Request) {
		var req hostv1.ReportHookEventRequest
		if c := h.hostRequest(w, r, &req); c != nil {
			hostResult(w, http.StatusOK, nil, c.ReportHookEvent(r.Context(), &req))
		}
	})
	mux.HandleFunc("POST /api/host/launch-plan", func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Agent, Root, Group, Workflow, Node string }
		if !agentBody.decode(w, r, &req) {
			return
		}
		plan, err := h.ensureAgent().PreviewLaunchPlan(r.Context(), req.Agent, cmp.Or(req.Root, h.activeRoot()), req.Group, req.Workflow, req.Node)
		if err != nil && status.Code(err) == codes.Unknown {
			apiError(w, http.StatusServiceUnavailable, err)
			return
		}
		hostResult(w, http.StatusOK, plan, err)
	})
}

func (h *libraryHost) hostSpawn(w http.ResponseWriter, r *http.Request) {
	var req hostv1.SpawnAgentRequest
	c := h.hostRequest(w, r, &req)
	if c == nil {
		return
	}
	req.VaultRoot = cmp.Or(req.VaultRoot, h.activeRoot())
	if req.CapabilityRules == nil {
		rules, err := h.getAgentConfig().HostCapabilityRules(req.VaultRoot, req.GroupId, cmp.Or(req.Kind, req.Command))
		if err != nil {
			apiError(w, http.StatusBadRequest, err)
			return
		}
		req.CapabilityRules = rules
	}
	agent, err := c.SpawnAgent(r.Context(), &req)
	hostResult(w, http.StatusCreated, agent, err)
}

func (h *libraryHost) hostEvents(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	after, err := strconv.ParseUint(cmp.Or(q.Get("after_seq"), q.Get("after"), "0"), 10, 64)
	if err != nil {
		apiError(w, http.StatusBadRequest, errors.New("invalid after_seq"))
		return
	}
	limit, err := strconv.ParseUint(cmp.Or(q.Get("limit"), "0"), 10, 32)
	if err != nil {
		apiError(w, http.StatusBadRequest, errors.New("invalid event limit"))
		return
	}
	c := h.hostRequest(w, r, nil)
	if c == nil {
		return
	}
	machine, agent := q.Get("machine"), cmp.Or(q.Get("agent_id"), q.Get("agent"))
	if q.Get("stream") != "1" && !strings.Contains(r.Header.Get("Accept"), "text/event-stream") {
		res, err := c.ListRecentEvents(r.Context(), &hostv1.ListRecentEventsRequest{
			Machine: machine, AgentId: agent, AfterSeq: after, Limit: uint32(limit),
		})
		hostResult(w, http.StatusOK, res, err)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	if r.Method == http.MethodHead {
		return
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	stream, err := c.SubscribeEvents(ctx, &hostv1.SubscribeEventsRequest{
		Machine: machine, AgentId: agent, AfterSeq: after, IncludeUnmanaged: hostFlag(q.Get("unmanaged")),
	})
	if err != nil {
		hostError(w, err)
		return
	}
	rc := http.NewResponseController(w)
	if rc.Flush() != nil {
		return
	}
	for {
		frame, err := stream.Recv()
		if err != nil {
			return
		}
		data, err := hostJSON.Marshal(frame.GetEvent())
		if err != nil {
			return
		}
		_ = rc.SetWriteDeadline(time.Now().Add(5 * time.Second))
		if _, err := fmt.Fprintf(w, "data: %s\n\n", data); err != nil || rc.Flush() != nil {
			return
		}
		_ = rc.SetWriteDeadline(time.Time{})
	}
}
