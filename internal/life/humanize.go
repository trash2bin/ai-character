// Время словами для контекста: названия месяцев это данные канона, а не инструкция модели.
package life

import (
	"fmt"
	"time"
)

var months = [...]string{
	"января", "февраля", "марта", "апреля", "мая", "июня",
	"июля", "августа", "сентября", "октября", "ноября", "декабря",
}

func humanTime(at time.Time) string {
	return fmt.Sprintf("%d %s, %02d:%02d", at.Day(), months[at.Month()-1], at.Hour(), at.Minute())
}
