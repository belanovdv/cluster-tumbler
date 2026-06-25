// executor.go определяет RoleExecutor и направляет желаемое состояние на сходимость (Reconcile) или режим только-зондирования (ReconcileDisabled).
package agent

import (
	"context"
	"time"
)

type RoleExecutor struct {
	Runner        *RoleExecActorRunner
	Actors        map[ActorName][]string
	Converge      time.Duration
	RetryInterval time.Duration
}

type RoleRequest struct {
	ClusterGroup    string
	ManagementGroup string
	NodeID          string
	Role            string
	Desired         string
}

type RoleStatus struct {
	State   string
	Health  string
	Details map[string]any
	// Fatal указывает что актор завершился с exec_error (файл не найден / нет прав).
	// Такое состояние не исправится само - воркер должен завершить процесс.
	Fatal bool
	// ConvergeFailed: бюджет сходимости исчерпан.
	// Повтор запрещен до явной смены desired.
	ConvergeFailed bool
}

func (e *RoleExecutor) build(req RoleRequest, name ActorName, cmd []string) ActorRequest {
	return ActorRequest{
		Name:            name,
		Command:         cmd,
		ClusterGroup:    req.ClusterGroup,
		ManagementGroup: req.ManagementGroup,
		NodeID:          req.NodeID,
		Role:            req.Role,
		Desired:         req.Desired,
	}
}

// forceStop запускает актор force_stop для корректного завершения роли при таймауте пассивной сходимости.
func (e *RoleExecutor) forceStop(ctx context.Context, req RoleRequest) RoleStatus {
	cmd, ok := e.Actors[ForceStop]
	if !ok {
		return success("passive", ActorResult{})
	}

	res := e.Runner.Run(ctx, e.build(req, ForceStop, cmd), 1)

	if res.ErrorType == ErrorExec {
		return fatalExec(res)
	}

	if res.OK {
		return success("passive", res)
	}

	return failedActor(res)
}

// Reconcile - точка входа для сходимости роли; перенаправляет на apply для active или passive.
func (e *RoleExecutor) Reconcile(ctx context.Context, req RoleRequest, onTransition func(RoleStatus)) RoleStatus {
	switch req.Desired {
	case "active":
		return e.apply(ctx, req, ProbeActive, SetActive, "active", "promoting", onTransition)
	case "passive":
		return e.apply(ctx, req, ProbePassive, SetPassive, "passive", "demoting", onTransition)
	default:
		return failed("unsupported desired state")
	}
}

// ReconcileStayActive поддерживает роль в активном состоянии независимо от desired.
// Используется для active_active ролей: зондирует активность и активирует если нужно.
func (e *RoleExecutor) ReconcileStayActive(ctx context.Context, req RoleRequest, onTransition func(RoleStatus)) RoleStatus {
	cmd, ok := e.Actors[ProbeActive]
	if !ok {
		return RoleStatus{
			State:  "failed",
			Health: "failed",
			Details: map[string]any{"message": "no probe_active actor configured"},
		}
	}

	res := e.Runner.Run(ctx, e.build(req, ProbeActive, cmd), 1)
	if res.ErrorType == ErrorExec {
		return fatalExec(res)
	}
	if res.OK {
		return success("active", res)
	}

	// Not active yet: converge to active.
	return e.apply(ctx, req, ProbeActive, SetActive, "active", "promoting", onTransition)
}

// AutoDetectDesired запускает probe_active, затем probe_passive и возвращает первое успешное состояние.
// Используется при managed=false чтобы обнаружить фактическое состояние роли и синхронизировать desired.
// Возвращает "" если оба probe упали - desired остается без изменений.
func (e *RoleExecutor) AutoDetectDesired(ctx context.Context, req RoleRequest) string {
	if cmd, ok := e.Actors[ProbeActive]; ok {
		r := req
		r.Desired = "active"
		res := e.Runner.Run(ctx, e.build(r, ProbeActive, cmd), 1)
		if res.OK && !res.Warn {
			return "active"
		}
	}
	if cmd, ok := e.Actors[ProbePassive]; ok {
		r := req
		r.Desired = "passive"
		res := e.Runner.Run(ctx, e.build(r, ProbePassive, cmd), 1)
		if res.OK && !res.Warn {
			return "passive"
		}
	}
	return ""
}

// ReconcileDisabled запускает зонд, соответствующий желаемому состоянию, без выполнения действий сходимости.
// Используется при managed=false: воркер наблюдает за состоянием, но не пытается его изменить.
// Зонд успешен -> actual=desired, health=ok. Зонд неуспешен -> actual=failed, health=failed.
func (e *RoleExecutor) ReconcileDisabled(ctx context.Context, req RoleRequest) RoleStatus {
	var probeActor ActorName
	switch req.Desired {
	case "active":
		probeActor = ProbeActive
	case "passive":
		probeActor = ProbePassive
	default:
		return failed("unsupported desired state for disabled control mode")
	}

	cmd, ok := e.Actors[probeActor]
	if !ok {
		return RoleStatus{
			State:  "failed",
			Health: "failed",
			Details: map[string]any{"message": "no probe actor configured"},
		}
	}

	res := e.Runner.Run(ctx, e.build(req, probeActor, cmd), 1)
	if res.ErrorType == ErrorExec {
		return fatalExec(res)
	}
	if res.OK {
		return success(req.Desired, res)
	}

	return RoleStatus{
		State:  "failed",
		Health: "failed",
		Details: map[string]any{
			"error":   "probe failed: actual state does not match desired",
			"message": combineOutput(res.Stdout, res.Stderr),
		},
	}
}
