package syncer

import (
	"bytes"
	"errors"
	"os"

	"github.com/local/rsreu-schedule/internal/model"
)

func validFeed(b []byte) bool {
	return bytes.HasPrefix(b, []byte("BEGIN:VCALENDAR\r\nVERSION:2.0\r\n")) && bytes.HasSuffix(b, []byte("END:VCALENDAR\r\n")) &&
		bytes.Count(b, []byte("\r\nBEGIN:VEVENT\r\n")) == bytes.Count(b, []byte("\r\nEND:VEVENT\r\n"))
}

// ReadFeed не обращается к вузу. Если временный каталог потерян после
// перезапуска, восстанавливаем из SQLite, прежде чем ответить подписчику.
func (s *Service) ReadFeed(sub model.Subscription) ([]byte, error) {
	path := s.FeedPath(sub.Faculty, sub.Group)
	b, err := os.ReadFile(path)
	if err == nil && validFeed(b) {
		return b, nil
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		s.feedFailure("Не удалось прочитать календарь группы " + sub.Label)
		return nil, err
	}
	if writeErr := s.publish(s.st.Settings(), sub); writeErr != nil {
		// Новой подписке без первого прохода нужен валидный документ для webcal.
		// Старый календарь никогда не заменяем пустой заглушкой.
		if errors.Is(err, os.ErrNotExist) && errors.Is(writeErr, errNoCoverage) && sub.LastSyncAt == "" {
			return []byte("BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:-//rsreu-schedule//RU\r\nEND:VCALENDAR\r\n"), nil
		}
		s.feedFailure("Не удалось восстановить календарь группы " + sub.Label)
		return nil, writeErr
	}
	return os.ReadFile(path)
}

// last_seen изменяется при каждом успешном обходе. Не заставляем
// подписчиков заново загружать тот же календарь только из-за меток обхода.
// Сравниваем и SEQUENCE, и UID, и все отображаемые поля, в том числе VALARM.
func sameFeed(a, b []byte) bool {
	if !validFeed(a) || len(a) != len(b) {
		return false
	}
	for len(a) > 0 {
		x, restA, _ := bytes.Cut(a, []byte("\r\n"))
		y, restB, _ := bytes.Cut(b, []byte("\r\n"))
		if !bytes.Equal(x, y) {
			key, _, _ := bytes.Cut(x, []byte(":"))
			other, _, _ := bytes.Cut(y, []byte(":"))
			if !bytes.Equal(key, other) || (string(key) != "DTSTAMP" && string(key) != "LAST-MODIFIED") {
				return false
			}
		}
		a, b = restA, restB
	}
	return len(b) == 0
}
