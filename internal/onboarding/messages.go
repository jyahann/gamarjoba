package onboarding

import (
	"errors"
	"fmt"

	"github.com/takshibayev-r/gamarjoba/internal/searchplans"
)

const welcomeText = `Привет! Я помогу подготовить поиск работы.

Для начала напиши, какую должность ты ищешь.
Например: Flutter Developer или Product Designer.`

const (
	continueRoleText        = `Продолжим настройку. Напиши желаемую должность.`
	continueMarketText      = `Продолжим настройку. Напиши целевой рынок или локацию, например: Казахстан, Германия или Remote worldwide.`
	askMarketText           = `Отлично. Теперь напиши целевой рынок или локацию, например: Казахстан, Германия или Remote worldwide.`
	restartText             = `Настройка сброшена. Напиши желаемую должность.`
	startRequiredText       = `Сначала отправь /start, чтобы настроить профиль.`
	profileMissingText      = `Профиль ещё не настроен. Отправь /start.`
	completedUnexpectedText = `Профиль уже настроен. Используй /profile для просмотра или /restart для настройки заново.`
	unsupportedMessageText  = `Отправь текстовую команду или резюме в формате PDF/DOCX. Используй /help.`
	unknownCommandText      = `Неизвестная команда. Используй /help, чтобы увидеть доступные команды.`
	helpText                = `Доступные команды:
/start — начать или продолжить настройку
/profile — посмотреть профиль
/restart — настроить профиль заново
/resume — показать активное резюме
/delete_resume — удалить активное резюме
/help — показать эту справку`
)

func validationMessage(field string, err error) string {
	switch {
	case errors.Is(err, ErrTextEmpty), errors.Is(err, ErrTextTooShort):
		return fmt.Sprintf("Укажи %s текстом минимум из %d символов.", field, MinTextLength)
	case errors.Is(err, ErrTextTooLong):
		return fmt.Sprintf("Слишком длинное значение. Максимум — %d символов.", MaxTextLength)
	default:
		return "Не удалось прочитать текст. Попробуй отправить его ещё раз."
	}
}

func completedProfileText(profile searchplans.Profile) string {
	return fmt.Sprintf(
		"Профиль готов.\n\nДолжность: %s\nРынок: %s\n\nСледующим шагом мы добавим загрузку резюме.",
		value(profile.DesiredRole),
		value(profile.TargetMarket),
	)
}

func existingProfileText(profile searchplans.Profile) string {
	return fmt.Sprintf(
		"Профиль уже настроен.\n\nДолжность: %s\nРынок: %s\n\nИспользуй /profile для просмотра или /restart для настройки заново.",
		value(profile.DesiredRole),
		value(profile.TargetMarket),
	)
}

func profileText(profile searchplans.Profile) string {
	switch profile.OnboardingStep {
	case searchplans.StepAwaitingRole:
		return "Профиль ещё не завершён.\n\nДолжность: не указана\nРынок: не указан\n\nСейчас отправь желаемую должность."
	case searchplans.StepAwaitingMarket:
		return fmt.Sprintf(
			"Профиль ещё не завершён.\n\nДолжность: %s\nРынок: не указан\n\nСейчас отправь целевой рынок или локацию.",
			value(profile.DesiredRole),
		)
	case searchplans.StepCompleted:
		return fmt.Sprintf(
			"Должность: %s\nРынок: %s\n\nОтправь PDF/DOCX файлом или используй /resume.",
			value(profile.DesiredRole),
			value(profile.TargetMarket),
		)
	default:
		return "Не удалось определить состояние профиля. Используй /restart."
	}
}

func value(input *string) string {
	if input == nil || *input == "" {
		return "не указано"
	}
	return *input
}
