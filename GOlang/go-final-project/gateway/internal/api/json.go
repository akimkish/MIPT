package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
)

// maxBodyBytes ограничивает размер JSON до 1 МиБ перед декодированием.
const maxBodyBytes = 1 << 20

// errorResponse задаёт общий JSON-формат HTTP-ошибки Gateway.
type errorResponse struct {
	// Error содержит сообщение об ошибке для клиента.
	Error string `json:"error"`
}

// readJSONBody читает тело с ограничением размера, общим для одиночных и пакетных запросов.
func readJSONBody(w http.ResponseWriter, r *http.Request) ([]byte, error) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	if err != nil {
		return nil, errors.New("could not read JSON body (maximum 1 MiB)")
	}
	return body, nil
}

// readJSON читает и декодирует один объект в переданный DTO.
func readJSON(w http.ResponseWriter, r *http.Request, dst any) error {
	body, err := readJSONBody(w, r)
	if err != nil {
		return err
	}
	return decodeJSONObject(body, dst)
}

// decodeJSONObject проверяет форму объекта, отклоняет null в полях и декодирует DTO.
func decodeJSONObject(body []byte, dst any) error {
	// Разбираем ровно один объект и отклоняем явно переданный null в полях.
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(body, &fields); err != nil || fields == nil {
		return errors.New("expected one JSON object")
	}
	for _, value := range fields {
		if bytes.Equal(value, []byte("null")) {
			return errors.New("JSON fields must not be null")
		}
	}
	if err := json.Unmarshal(body, dst); err != nil {
		return errors.New("invalid JSON field type or value")
	}
	return nil
}

// writeJSON кодирует ответ до отправки статуса и устанавливает JSON Content-Type.
func writeJSON(w http.ResponseWriter, status int, value any) {
	body, err := json.Marshal(value)
	if err != nil {
		log.Printf("encode HTTP response: %v", err)
		status = http.StatusInternalServerError
		body = []byte(`{"error":"internal server error"}`)
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if _, err := w.Write(body); err != nil {
		log.Printf("write HTTP response: %v", err)
	}
}

// writeError пишет указанный HTTP-статус и объект с полем error.
func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, errorResponse{Error: message})
}

// internalError оставляет подробности в журнале и отправляет клиенту нейтральный 500.
func internalError(w http.ResponseWriter, err error) {
	log.Printf("ledger operation: %v", err)
	writeError(w, http.StatusInternalServerError, "internal server error")
}
