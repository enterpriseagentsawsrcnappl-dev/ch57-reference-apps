package awssdk

import (
	"context"
	"errors"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"eaip/errs"
)

// classify maps SDK failures onto the EAIP contract:
//   - a rejected condition (ConditionalCheckFailedException, or a transaction
//     cancelled with a ConditionalCheckFailed reason) becomes errs.ErrConditionFailed;
//   - a cancelled context or deadline is returned unchanged;
//   - every other failure (throttling, conflicts, service errors, transport) becomes errs.ErrUnavailable.
//
// Internal SDK text is kept in the wrapped chain for logs and never returned to API clients.
func classify(ctx context.Context, err error) error {
	if err == nil {
		return nil
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	var ccf *types.ConditionalCheckFailedException
	if errors.As(err, &ccf) {
		return errs.ErrConditionFailed
	}
	var tce *types.TransactionCanceledException
	if errors.As(err, &tce) {
		for _, r := range tce.CancellationReasons {
			if r.Code != nil && *r.Code == "ConditionalCheckFailed" {
				return errs.ErrConditionFailed
			}
		}
		return fmt.Errorf("%w: transaction cancelled: %v", errs.ErrUnavailable, err)
	}
	return fmt.Errorf("%w: %v", errs.ErrUnavailable, err)
}
