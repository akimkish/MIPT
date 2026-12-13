package ledger

// Validatable описывает значение, которое умеет проверять свои поля.
type Validatable interface {
	// Validate возвращает ошибку, если поля объекта не подходят для сохранения.
	Validate() error
}

// CheckValid вызывает метод Validate конкретного значения и возвращает его ошибку.
func CheckValid(v Validatable) error {
	return v.Validate()
}
