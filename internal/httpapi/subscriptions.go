package httpapi

import (
	"net/http"

	"github.com/sajad-ahmadi-s/azmoon-saz-backend/internal/subscriptions"
)

type subscriptionHandlers struct{ repository subscriptions.Repository }

func (handlers subscriptionHandlers) read(responseWriter http.ResponseWriter, request *http.Request) {
	account, ok := requireOrganizer(responseWriter, request)
	if !ok {
		return
	}
	summary, err := handlers.repository.Read(request.Context(), account.ID)
	if err == subscriptions.ErrNotFound {
		writeError(responseWriter, http.StatusNotFound, "subscription_not_found", "No active subscription was found.")
		return
	}
	if err != nil {
		writeError(responseWriter, http.StatusInternalServerError, "internal_error", "The subscription could not be loaded.")
		return
	}
	writeJSON(responseWriter, http.StatusOK, summary)
}
