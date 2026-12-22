package notify

import (
	"testing"

	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

func TestCarrierAggregate(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name   string
		states []lgtmv1.DeliveryState
		want   lgtmv1.DeliveryState
	}{
		{"no carrier", nil, 5},
		{"waiting for the second carrier", []lgtmv1.DeliveryState{2, 1}, 1},
		{"failure stays visible after partial success", []lgtmv1.DeliveryState{2, 4}, 4},
		{"unknown outcome stays visible", []lgtmv1.DeliveryState{2, 6}, 6},
		{"disabled carrier does not hide success", []lgtmv1.DeliveryState{5, 2}, 2},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			var deliveries []*lgtmv1.Delivery
			for _, state := range test.states {
				deliveries = append(deliveries, &lgtmv1.Delivery{State: state})
			}
			if got := aggregateDelivery(deliveries); got != test.want {
				t.Fatalf("The aggregate was %s, want %s.", got, test.want)
			}
		})
	}
}
