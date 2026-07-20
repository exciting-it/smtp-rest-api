package api

import "encoding/json"

// ErrorBody is the JSON envelope for every non-2xx response.
type ErrorBody struct {
	Error ErrorDetail `json:"error"`
}

type ErrorDetail struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	RequestID string `json:"requestId,omitempty"`
}

// SendResponseBody is the JSON envelope for a successful POST /v1/send.
type SendResponseBody struct {
	Status             string `json:"status"`
	MessageID          string `json:"messageId"`
	AcceptedRecipients int    `json:"acceptedRecipients"`
}

func marshalError(status int, code, message, requestID string) (int, []byte) {
	body, _ := json.Marshal(ErrorBody{Error: ErrorDetail{Code: code, Message: message, RequestID: requestID}})
	return status, body
}
