package command

import (
	"fmt"
	"strconv"

	"github.com/spf13/cobra"

	"github.com/parstis/bnpl-backend/cmd/bnpl/bootstrap"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

var (
	requeueBlockedRequestID    string
	requeueBlockedOwnerVersion int64
)

var requeueBlockedDeliveryCmd = &cobra.Command{
	Use:   "requeue-blocked",
	Short: "Requeue a blocked Merchant participation progress delivery",
	Long: `Move one blocked progress delivery back to pending for operator recovery.

Preserves the immutable progress event_id and payload, the same owner_version,
and LockVersion fencing (does not reset attempt identity). Ordering among
versions for the same request_id is unchanged.

Requires an authorized operator environment with normal-role DB access and the
configured Merchant participation repositories. Inspect blocked rows before
requeue; do not invent owner_version values.`,
	Args: cobra.NoArgs,
	RunE: requeueBlockedDelivery,
}

func requeueBlockedDelivery(cmd *cobra.Command, _ []string) error {
	requestID, err := model.ParseMerchantParticipationRequestID(requeueBlockedRequestID)
	if err != nil || requestID.IsZero() {
		return fmt.Errorf("invalid request_id")
	}

	if requeueBlockedOwnerVersion <= 0 {
		return fmt.Errorf("owner_version must be positive")
	}

	if err := bootstrap.RequeueBlockedMerchantProgress(
		cmd.Context(),
		requestID,
		requeueBlockedOwnerVersion,
	); err != nil {
		return err
	}

	_, err = fmt.Fprintf(
		cmd.OutOrStdout(),
		"requeued blocked delivery request_id=%s owner_version=%s\n",
		requestID.String(),
		strconv.FormatInt(requeueBlockedOwnerVersion, 10),
	)
	return err
}

func init() {
	requeueBlockedDeliveryCmd.Flags().StringVar(
		&requeueBlockedRequestID,
		"request-id",
		"",
		"Merchant participation request_id (UUID)",
	)
	requeueBlockedDeliveryCmd.Flags().Int64Var(
		&requeueBlockedOwnerVersion,
		"owner-version",
		0,
		"Exact owner_version of the blocked delivery row",
	)
	_ = requeueBlockedDeliveryCmd.MarkFlagRequired("request-id")
	_ = requeueBlockedDeliveryCmd.MarkFlagRequired("owner-version")
	merchantParticipationCmd.AddCommand(requeueBlockedDeliveryCmd)
}
