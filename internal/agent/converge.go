// converge.go реализует цикл сходимости probe->set, используемый RoleExecutor.
package agent

import (
	"context"
	"errors"
	"time"
)

// apply - основной цикл сходимости: probe -> (уведомление о переходе) -> set, с повторами до успеха или истечения таймаута сходимости.
func (e *RoleExecutor) apply(
	ctx context.Context,
	req RoleRequest,
	probe ActorName,
	set ActorName,
	target string,
	transitionState string,
	onTransition func(RoleStatus),
) RoleStatus {

	deadlineCtx, cancel := context.WithTimeout(ctx, e.Converge)
	defer cancel()

	attempt := 0

	for {
		select {
		case <-deadlineCtx.Done():
			// forceStop только при истечении converge-таймаута (не при отмене ctx извне).
			// При отмене ctx (смена desired) force_stop не нужен - новый цикл начнется сразу.
			// force_stop - это fencing (kill/iptables/shutdown): результат не анализируется,
			// actual не меняется - итог всегда failed с запретом retry до смены desired.
			if target == "passive" && errors.Is(deadlineCtx.Err(), context.DeadlineExceeded) {
				forceCtx, forceCancel := context.WithTimeout(context.Background(), e.Runner.Timeout)
				defer forceCancel()
				e.forceStop(forceCtx, req)
			}
			s := failed("converge timeout")
			s.ConvergeFailed = true
			return s
		default:
		}

		attempt++

		// ---------- PROBE ----------
		var probeOutput string
		if cmd, ok := e.Actors[probe]; ok {
			res := e.Runner.Run(deadlineCtx, e.build(req, probe, cmd), attempt)

			if res.OK {
				return success(target, res)
			}

			// без повтора при exec_error
			if res.ErrorType == ErrorExec {
				return fatalExec(res)
			}

			probeOutput = combineOutput(res.Stdout, res.Stderr)
		}

		// Уведомление о переходе с актуальным выводом probe на каждой итерации.
		if onTransition != nil {
			msg := probeOutput
			if msg == "" {
				msg = "Convergence in progress"
			}
			onTransition(RoleStatus{
				State:  transitionState,
				Health: "warning",
				Details: map[string]any{
					"message": msg,
				},
			})
		}

		// ---------- SET ----------
		if cmd, ok := e.Actors[set]; ok {
			res := e.Runner.Run(deadlineCtx, e.build(req, set, cmd), attempt)

			// без повтора при exec_error
			if res.ErrorType == ErrorExec {
				return fatalExec(res)
			}
		}

		time.Sleep(e.RetryInterval)
	}
}
func success(state string, res ActorResult) RoleStatus {
	health := "ok"
	if res.Warn {
		health = "warning"
	}
	return RoleStatus{
		State:   state,
		Health:  health,
		Details: map[string]any{"message": combineOutput(res.Stdout, res.Stderr)},
	}
}

func fatalExec(res ActorResult) RoleStatus {
	s := failedActor(res)
	s.Fatal = true
	return s
}

func failedActor(res ActorResult) RoleStatus {
	return RoleStatus{
		State:  "failed",
		Health: "failed",
		Details: map[string]any{
			"error":      res.Error,
			"error_type": res.ErrorType,
			"exit_code":  res.ExitCode,
			"message":    combineOutput(res.Stdout, res.Stderr),
		},
	}
}

func combineOutput(stdout, stderr string) string {
	switch {
	case stdout != "" && stderr != "":
		return stdout + "\n" + stderr
	case stdout != "":
		return stdout
	default:
		return stderr
	}
}

func failed(msg string) RoleStatus {
	return RoleStatus{
		State:   "failed",
		Health:  "failed",
		Details: map[string]any{"message": msg},
	}
}
