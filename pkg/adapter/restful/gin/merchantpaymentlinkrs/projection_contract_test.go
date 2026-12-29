package merchantpaymentlinkrs

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantpaymentlinkuc"
	"github.com/stretchr/testify/require"
)

func TestPaymentLinkProjectionPreservesWireContract(t *testing.T) {
	now := time.Date(2026, 12, 28, 7, 6, 5, 123456789, time.FixedZone("test", 12600))
	id := model.MerchantPaymentLinkID(uuid.New())
	point := model.MerchantAcceptancePointID(uuid.New())
	merchant := model.ExternalMerchantID(uuid.New())
	for name, output := range map[string]merchantpaymentlinkuc.RotateOutput{
		"nil_retiring":       {LinkID: id, RootLinkID: id, ExternalMerchantID: merchant},
		"populated_retiring": {LinkID: id, RootLinkID: id, ExternalMerchantID: merchant, PointID: &point, ActivationRevision: 2, PreviewOnly: false, Version: 9007199254740993, Status: model.MerchantPaymentLinkStatus("active"), PublicToken: "opaque", ValidFrom: now, ExpiresAt: now, Replayed: true, Retiring: &merchantpaymentlinkuc.RetiringLink{LinkID: id, Version: 9007199254740992, ValidUntil: now}},
	} {
		t.Run(name, func(t *testing.T) {
			// Baseline rotate.go constructed this value inline at the response writer.
			var retiring *retiringLinkResponse
			if output.Retiring != nil {
				retiring = &retiringLinkResponse{LinkID: output.Retiring.LinkID, Version: output.Retiring.Version, ValidUntil: output.Retiring.ValidUntil}
			}
			baseline := rotateResponse{
				PreviewOnly: output.PreviewOnly, PointID: output.PointID, ActivationRevision: output.ActivationRevision, LinkID: output.LinkID, RootLinkID: output.RootLinkID,
				ExternalMerchantID: output.ExternalMerchantID, Version: output.Version, Status: output.Status, PublicToken: output.PublicToken, ValidFrom: output.ValidFrom,
				Retiring: retiring, ExpiresAt: output.ExpiresAt, Replayed: output.Replayed,
			}
			want, err := json.Marshal(baseline)
			require.NoError(t, err)
			got, err := json.Marshal(toRotateResponse(output))
			require.NoError(t, err)
			require.Equal(t, string(want), string(got))
		})
	}
	for name, links := range map[string][]merchantpaymentlinkuc.LinkView{"nil": nil, "empty": {}, "one": {{LinkID: id, ExternalMerchantID: merchant, PointID: &point, Version: 9007199254740993, ValidFrom: now}}} {
		t.Run(name, func(t *testing.T) {
			baseline := make([]linkResponse, 0, len(links))
			for _, link := range links {
				baseline = append(baseline, toLinkResponse(link))
			}
			want, err := json.Marshal(baseline)
			require.NoError(t, err)
			got, err := json.Marshal(toLinkResponses(links))
			require.NoError(t, err)
			require.Equal(t, string(want), string(got))
		})
	}
	for name, ids := range map[string][]model.MerchantPaymentLinkID{"nil": nil, "empty": {}, "one": {id}} {
		t.Run("revoke_"+name, func(t *testing.T) {
			req := merchantpaymentlinkuc.RevokeOutput{RootLinkID: id, RevokedIDs: ids, RevokedAt: now}
			want, err := json.Marshal(revokeResponse{RootLinkID: id, RevokedIDs: ids, RevokedAt: now})
			require.NoError(t, err)
			got, err := json.Marshal(toRevokeResponse(req))
			require.NoError(t, err)
			require.Equal(t, string(want), string(got))
		})
	}
}

func TestPointPaymentLinkResponseExactPlanPair(t *testing.T) {
	point := model.MerchantAcceptancePointID(uuid.New())
	outlet := model.ExternalOutletID(uuid.New())
	selection := model.PointActivationPlanSelection{PlanID: model.FinancingPlanID(uuid.New()), PlanVersionID: model.FinancingPlanVersionID(uuid.New())}
	second := model.PointActivationPlanSelection{PlanID: model.FinancingPlanID(uuid.New()), PlanVersionID: model.FinancingPlanVersionID(uuid.New())}
	assertPair := func(value any, expected *model.PointActivationPlanSelection) {
		t.Helper()
		data, err := json.Marshal(value)
		require.NoError(t, err)
		var object map[string]any
		require.NoError(t, json.Unmarshal(data, &object))
		if expected == nil {
			require.NotContains(t, object, "plan_id")
			require.NotContains(t, object, "plan_version_id")
			return
		}
		require.Equal(t, expected.PlanID.String(), object["plan_id"])
		require.Equal(t, expected.PlanVersionID.String(), object["plan_version_id"])
		require.NotContains(t, object, "external_outlet_id")
	}
	assertPair(toPointCreateResponse(merchantpaymentlinkuc.IssuePointLinkOutput{
		Publication: model.PublishedMerchantPointPaymentLink{
			Scope: model.MerchantPointPaymentLinkScope{AcceptancePointID: point},
			Plan:  selection,
		},
	}), &selection)
	assertPair(toCreateResponse(merchantpaymentlinkuc.CreateOutput{ExternalOutletID: outlet}), nil)

	// List and History use the same collection mapper as Get's individual row.
	views := []merchantpaymentlinkuc.LinkView{
		{PointID: &point, PointPlan: selection},
		{PointID: &point, PointPlan: second},
		{ExternalOutletID: outlet},
	}
	items := toLinkResponses(views)
	require.Len(t, items, 3)
	assertPair(items[0], &selection)
	assertPair(items[1], &second)
	assertPair(items[2], nil)
	assertPair(toLinkResponse(views[1]), &second)
	assertPair(toLinkResponse(merchantpaymentlinkuc.LinkView{PointID: &point, PointPlan: model.PointActivationPlanSelection{PlanID: selection.PlanID}}), nil)
	assertPair(toLinkResponse(merchantpaymentlinkuc.LinkView{ExternalOutletID: outlet, PointPlan: selection}), nil)

	for _, replay := range []bool{false, true} {
		assertPair(toRotateResponse(merchantpaymentlinkuc.RotateOutput{PointID: &point, PointPlan: selection, Replayed: replay}), &selection)
		assertPair(toRotateResponse(merchantpaymentlinkuc.RotateOutput{PointPlan: selection, Replayed: replay}), nil)
	}
}
