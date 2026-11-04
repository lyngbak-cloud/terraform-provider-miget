package provider

import (
	"strings"
	"testing"

	"github.com/lyngbak-cloud/lyngbak-go"
)

func TestDiagFromError_payment(t *testing.T) {
	d := diagFromError("Error creating resource", &lyngbak.CheckoutRequiredError{Message: "Please complete the checkout", CheckoutURL: "https://c.example/x"})
	require(t, d.HasError() && strings.Contains(d[0].Detail(), "https://c.example/x"))
	d = diagFromError("Error creating resource", &lyngbak.PaymentPendingError{Message: "awaiting payment", OrderID: "ord-1"})
	require(t, strings.Contains(d[0].Detail(), "ord-1") && strings.Contains(d[0].Detail(), "terraform import"))
	d = diagFromError("Error reading app", &lyngbak.APIError{StatusCode: 422, Errors: []string{"bad"}})
	require(t, strings.Contains(d[0].Detail(), "bad"))
	d = diagFromUpdateError("Unable to update resource", &lyngbak.CheckoutRequiredError{Message: "Please complete the checkout", CheckoutURL: "https://c.example/x"})
	require(t, d.HasError() && strings.Contains(d[0].Detail(), "https://c.example/x") && strings.Contains(d[0].Detail(), "waiting for the checkout") && !strings.Contains(d[0].Detail(), "import"))
	d = diagFromUpdateError("Unable to update resource", &lyngbak.PaymentPendingError{Message: "awaiting payment", OrderID: "ord-1"})
	require(t, strings.Contains(d[0].Detail(), "ord-1") && strings.Contains(d[0].Detail(), "waiting for payment") && !strings.Contains(d[0].Detail(), "import"))
	d = diagFromUpdateError("Unable to update app", &lyngbak.APIError{StatusCode: 422, Errors: []string{"bad"}})
	require(t, strings.Contains(d[0].Detail(), "bad"))
}

func TestSplitID(t *testing.T) {
	p, err := splitID("p/KEY", 2)
	require(t, err == nil && len(p) == 2 && p[0] == "p" && p[1] == "KEY")
	for _, bad := range []string{"p", "p/", "a/b/c", "/k"} {
		_, err = splitID(bad, 2)
		require(t, err != nil && strings.Contains(err.Error(), "expected import ID in the form a/b"))
	}
}
