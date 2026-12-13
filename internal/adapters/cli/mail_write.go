package cli

import (
	"github.com/spf13/cobra"
	"github.com/yingyx/sjtu-bridge/client"
	"github.com/yingyx/sjtu-bridge/contracts"
	"io"
)

func addMailWriteCommands(root *cobra.Command, connection *string, input io.Reader, write func(any) error) {
	for _, id := range contracts.MailWriteIDs() {
		m, _ := contracts.PersonalMetadata(id)
		schema := contracts.MailWriteInputSchema(id)
		parts := contracts.CLIPath(id)
		parent := ensureCommandPath(root, parts[:len(parts)-1], m.CategoryLabel)
		var q contracts.MailWriteQuery
		var opts *jsonInputOptions
		flags := []string{"account", "resource", "view", "limit"}
		cmd := &cobra.Command{Use: parts[len(parts)-1], Short: m.Title, Long: m.Description, Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
			if e := requirePrivateConnection(*connection); e != nil {
				return e
			}
			raw, e := opts.read(cmd, input, q, flags, schema)
			if e != nil {
				return e
			}
			c, e := client.Open(*connection)
			if e != nil {
				return e
			}
			defer c.Close()
			out, e := c.Invoke(cmd.Context(), contracts.Invocation{Capability: id, Input: raw})
			if e != nil {
				return e
			}
			return write(out)
		}}
		cmd.Flags().StringVar(&q.AccountRef, "account", "", "")
		cmd.Flags().StringVar(&q.ResourceRef, "resource", "", "")
		cmd.Flags().StringVar(&q.View, "view", "mail_changed_v1", "")
		cmd.Flags().IntVar(&q.Limit, "limit", 1, "")
		if id != contracts.MailDraftCreateCapability {
			cmd.Flags().StringVar(&q.MessageID, "message-id", "", "")
			cmd.Flags().StringVar(&q.ExpectedModSeq, "expected-modseq", "", "")
			flags = append(flags, "message-id", "expected-modseq")
		}
		if id == contracts.MailFlagsCapability {
			cmd.Flags().StringVar(&q.State, "state", "", "")
			flags = append(flags, "state")
		}
		if id == contracts.MailDraftCreateCapability || id == contracts.MailDraftUpdateCapability {
			cmd.Flags().StringVar(&q.Subject, "subject", "", "")
			cmd.Flags().StringVar(&q.Body, "body", "", "")
			flags = append(flags, "subject", "body")
		}
		applySchemaFlagHelp(cmd, schema)
		opts = addJSONInputFlags(cmd)
		parent.AddCommand(cmd)
	}
}
