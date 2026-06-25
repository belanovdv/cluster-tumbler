// actors.go запускает субпроцессы-акторы роли и классифицирует результаты их завершения.
package agent

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"time"

	"go.uber.org/zap"
)

func trim(s string, max int) string {
	if max <= 0 || len(s) <= max {
		return s
	}
	return s[:max]
}

type RoleExecActorRunner struct {
	Timeout        time.Duration
	DetailsMaxSize int
	Log            *zap.Logger
}

func (r *RoleExecActorRunner) Run(ctx context.Context, req ActorRequest, attempt int) (res ActorResult) {
	start := time.Now()

	if r.Log != nil {
		defer func() {
			r.Log.Debug("actor result",
				zap.String("actor", string(req.Name)),
				zap.Bool("ok", res.OK),
				zap.Bool("warn", res.Warn),
				zap.Int("exit_code", res.ExitCode),
				zap.Duration("duration", res.Duration),
			)
		}()
	}

	// Контекст уже отменен - нормальное завершение цикла, не ошибка конфигурации.
	if ctx.Err() != nil {
		return ActorResult{
			OK:        false,
			ErrorType: ErrorTimeout,
			Error:     ctx.Err().Error(),
			Attempt:   attempt,
			StartedAt: start,
			EndedAt:   time.Now(),
		}
	}

	if len(req.Command) == 0 {
		return ActorResult{
			OK:        false,
			ErrorType: ErrorExec,
			Error:     "empty command",
			Attempt:   attempt,
			StartedAt: start,
			EndedAt:   time.Now(),
		}
	}

	path := req.Command[0]

	// жесткая проверка перед запуском (БЕЗ ПОВТОРА)
	if _, err := os.Stat(path); err != nil {
		return ActorResult{
			OK:        false,
			ErrorType: ErrorExec,
			Error:     "binary not accessible: " + err.Error(),
			Attempt:   attempt,
			StartedAt: start,
			EndedAt:   time.Now(),
		}
	}

	if r.Log != nil {
		r.Log.Debug("running actor",
			zap.String("actor", string(req.Name)),
			zap.Strings("cmd", req.Command),
			zap.Int("attempt", attempt),
		)
	}

	cctx, cancel := context.WithTimeout(ctx, r.Timeout)
	defer cancel()

	cmd := exec.CommandContext(cctx, path, req.Command[1:]...)

	cmd.Env = append(os.Environ(),
		"CT_ACTOR="+string(req.Name),
		"CT_CLUSTER_GROUP="+req.ClusterGroup,
		"CT_MANAGEMENT_GROUP="+req.ManagementGroup,
		"CT_NODE_ID="+req.NodeID,
		"CT_ROLE="+req.Role,
		"CT_DESIRED="+req.Desired,
	)

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err := cmd.Run()

	res = ActorResult{
		Attempt:   attempt,
		StartedAt: start,
		EndedAt:   time.Now(),
	}
	res.Duration = res.EndedAt.Sub(start)

	res.Stdout = trim(stdout.String(), r.DetailsMaxSize)
	res.Stderr = trim(stderr.String(), r.DetailsMaxSize)

	// таймаут
	if errors.Is(cctx.Err(), context.DeadlineExceeded) {
		res.OK = false
		res.ErrorType = ErrorTimeout
		res.Error = "timeout"
		res.ExitCode = -1
		return res
	}

	// ошибка запуска процесса
	if err != nil {
		res.OK = false

		// скрипт запущен, но завершился с ошибкой
		if ee, ok := err.(*exec.ExitError); ok {
			// exit 2: роль в корректном состоянии, но требует внимания администратора
			if ee.ExitCode() == 2 {
				res.OK = true
				res.Warn = true
				res.ExitCode = 2
				return res
			}
			res.ErrorType = ErrorExitCode
			res.ExitCode = ee.ExitCode()
			res.Error = err.Error()
			return res
		}

		// Контекст отменен во время выполнения команды (смена desired, остановка воркера).
		// Не является ошибкой конфигурации - повторный запуск не нужен.
		if ctx.Err() != nil {
			res.ErrorType = ErrorTimeout
			res.ExitCode = -1
			res.Error = ctx.Err().Error()
			return res
		}

		// невозможно запустить процесс (БЕЗ ПОВТОРА)
		res.ErrorType = ErrorExec
		res.ExitCode = -2
		res.Error = err.Error()
		return res
	}

	res.OK = true
	res.ExitCode = 0
	return res
}
