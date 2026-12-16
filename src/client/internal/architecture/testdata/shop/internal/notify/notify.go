// Package notify tells a customer about an order.
package notify

import (
	"context"
	"net/http"
	"os/exec"
	"strings"
)

const mailAddress = "https://api.mailer.dev/v3/send"

// OrderPlaced sends the receipt of an order by mail and prints its label.
func OrderPlaced(ctx context.Context, customer string) {
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, mailAddress, strings.NewReader(customer))
	if err == nil {
		_, _ = http.DefaultClient.Do(request)
	}
	_ = exec.CommandContext(ctx, "lpr", "-P", "labels").Run()
}
