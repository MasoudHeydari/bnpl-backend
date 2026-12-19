package command

import "github.com/spf13/cobra"

var merchantParticipationCmd = &cobra.Command{
	Use:   "merchant-participation",
	Short: "Operate Merchant participation progress deliveries",
	Long: `Operational commands for Merchant participation progress callbacks.

Use requeue-blocked to move a blocked progress delivery back to pending while
preserving event_id, payload, owner_version, lock_version, and ordering.`,
}

func init() {
	rootCmd.AddCommand(merchantParticipationCmd)
}
