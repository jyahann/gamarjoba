// Package botapp routes normalized Telegram updates to application services.
package botapp

import (
	"context"
	"strings"

	"github.com/takshibayev-r/gamarjoba/internal/notifications"
	"github.com/takshibayev-r/gamarjoba/internal/onboarding"
)

type Handler interface {
	Handle(context.Context, notifications.IncomingUpdate) (onboarding.Result, error)
}

type Service struct {
	onboarding Handler
	resumes    Handler
}

func New(onboardingService, resumeService Handler) *Service {
	return &Service{onboarding: onboardingService, resumes: resumeService}
}

func (s *Service) Handle(
	ctx context.Context,
	update notifications.IncomingUpdate,
) (onboarding.Result, error) {
	if update.Message.Kind == notifications.MessageDocument {
		return s.resumes.Handle(ctx, update)
	}
	command := commandName(update.Message.Text)
	if command == "resume" || command == "delete_resume" {
		return s.resumes.Handle(ctx, update)
	}
	return s.onboarding.Handle(ctx, update)
}

func commandName(text string) string {
	fields := strings.Fields(strings.TrimSpace(text))
	if len(fields) == 0 || !strings.HasPrefix(fields[0], "/") {
		return ""
	}
	command := strings.TrimPrefix(fields[0], "/")
	if at := strings.IndexByte(command, '@'); at >= 0 {
		command = command[:at]
	}
	return strings.ToLower(command)
}
