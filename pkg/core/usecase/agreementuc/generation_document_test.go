package agreementuc

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestGenerationRejectsIncompletePDFEnvelope(t *testing.T) {
	prefix := "%PDF-1.7\n1 0 obj\n<< /Type /Catalog >>\nendobj\n"
	whole := fmt.Sprintf("%sxref\n0 2\n0000000000 65535 f \n0000000009 00000 n \ntrailer\n<</Size 2/Root 1 0 R>>\nstartxref\n%d\n%%%%EOF\n", prefix, len(prefix))
	require.True(t, completeAgreementPDF([]byte(whole)))
	require.False(t, completeAgreementPDF([]byte(prefix+"%%EOF")))
	require.False(t, completeAgreementPDF([]byte(whole[:len(whole)-4])))
	require.False(t, completeAgreementPDF([]byte(fmt.Sprintf("%sxref\ntrailer\n<</Root 1 0 R>>\nstartxref\n%d\n%%%%EOF\n", prefix, 9))))
}
