package controller

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/log"

	"github.com/KlebersonDuarte/Sternway/api/v1alpha1"
	"github.com/KlebersonDuarte/Sternway/internal/gitops"
	"github.com/KlebersonDuarte/Sternway/internal/verdict"
)

const (
	refusedWithin   = 3 * time.Minute
	exchangeWithin  = 5 * time.Minute
	shortestRetry   = 5 * time.Second
	longestRetry    = time.Minute
	returnedVerdict = v1alpha1.Verdict(verdict.RolledBack)
)

func decideReturn(policy *v1alpha1.ReleasePolicy, checks []v1alpha1.ReleaseCheck, decision verdict.Decision, now time.Time) (verdict.Decision, *v1alpha1.Rollback) {
	if decision.Verdict != verdict.Rejected || policy.Spec.Rollback == nil {
		return decision, nil
	}
	held := func(reason verdict.Reason, why string) (verdict.Decision, *v1alpha1.Rollback) {
		return verdict.Decision{Verdict: verdict.Held, Reason: reason, Message: decision.Message + " " + why}, nil
	}
	if last(checks).Spec.ReturnOf != "" {
		return held(verdict.ReturnedVersionIsBad, "It came from a return, and one return never undoes another.")
	}
	target := destination(checks)
	if target < 0 {
		return held(verdict.NothingToReturnTo, "There is no approved version to return to.")
	}
	for _, later := range checks[target+1:] {
		if later.Spec.Irreversible {
			return held(verdict.ChangesDatabase, fmt.Sprintf("Version %s changed the database, and %s may not understand it.", later.Spec.Version, checks[target].Spec.Version))
		}
	}
	return decision, &v1alpha1.Rollback{Version: checks[target].Spec.Version, Image: checks[target].Spec.Image, Since: metav1.NewTime(now)}
}

// destination is the last approved version that did not fail later. The one being checked is never its own destination.
func destination(checks []v1alpha1.ReleaseCheck) int {
	if len(checks) == 0 {
		return -1
	}
	failed := []string{last(checks).Spec.Image}
	for i := len(checks) - 1; i >= 0; i-- {
		check := &checks[i]
		if slices.Contains(failed, check.Spec.Image) {
			continue
		}
		switch {
		case check.Status.Verdict == v1alpha1.Verdict(verdict.Passed):
			return i
		case wasBad(check):
			failed = append(failed, check.Spec.Image)
		}
	}
	return -1
}

// failureAfter keeps an approved version that failed later from looking like a good destination when the history is shortened.
func failureAfter(checks []v1alpha1.ReleaseCheck, approved int) int {
	for i := len(checks) - 1; i > approved && approved >= 0; i-- {
		if checks[i].Spec.Image == checks[approved].Spec.Image && wasBad(&checks[i]) {
			return i
		}
	}
	return -1
}

func wasBad(check *v1alpha1.ReleaseCheck) bool {
	switch check.Status.Verdict {
	case v1alpha1.Verdict(verdict.Rejected), returnedVerdict:
		return true
	case v1alpha1.Verdict(verdict.Held):
		return slices.Contains([]verdict.Reason{verdict.ReturnedVersionIsBad, verdict.NothingToReturnTo, verdict.ChangesDatabase, verdict.ReturnRefused}, verdict.Reason(check.Status.Reason))
	}
	return false
}

func returnOf(previous *v1alpha1.ReleaseCheck, image string) string {
	if previous == nil || previous.Status.Rollback == nil || previous.Status.Rollback.Image != image {
		return ""
	}
	return previous.Name
}

// cameBack is true when a version that was undone is still running long after the commit: someone published it again.
func cameBack(check *v1alpha1.ReleaseCheck, now time.Time) bool {
	return check.Status.Verdict == returnedVerdict && now.Sub(check.Status.Rollback.FinishedAt.Time) >= exchangeWithin
}

func (r *Releases) goBack(ctx context.Context, policy *v1alpha1.ReleasePolicy, check *v1alpha1.ReleaseCheck, now time.Time) (ctrl.Result, error) {
	rollback := check.Status.Rollback
	if policy.Spec.Rollback == nil {
		return ctrl.Result{RequeueAfter: betweenVisits}, r.finishReturn(ctx, check, "", "The automatic return was turned off.", now)
	}
	commit, err := r.Git.Return(ctx, gitops.Return{
		File:        policy.Spec.Rollback.File,
		From:        check.Spec.Image,
		To:          rollback.Image,
		Title:       fmt.Sprintf("revert: return %s to %s", check.Spec.Deployment, rollback.Version),
		Explanation: fmt.Sprintf("Version %s was rejected. %s", check.Spec.Version, check.Status.Message),
		Check:       identifierOf(check),
	})
	waited := now.Sub(rollback.Since.Time)
	switch {
	case err == nil:
		return ctrl.Result{RequeueAfter: betweenVisits}, r.finishReturn(ctx, check, commit, "", now)
	case errors.Is(err, gitops.ErrOtherVersion):
		return ctrl.Result{RequeueAfter: betweenVisits}, r.finishReturn(ctx, check, "", "Git already asks for another version.", now)
	case errors.Is(err, gitops.ErrRefused) && waited >= refusedWithin:
		rollback.FinishedAt = optionalTime(now)
		rollback.Problem = err.Error()
		return ctrl.Result{RequeueAfter: betweenVisits}, r.record(ctx, check, verdict.Decision{
			Verdict: verdict.Held, Reason: verdict.ReturnRefused, Message: fmt.Sprintf("%s The return was not made: %s.", check.Status.Message, err),
		}, now)
	}
	log.FromContext(ctx).Info("the return will be tried again", "check", check.Name, "reason", err.Error())
	if rollback.Problem != err.Error() {
		rollback.Problem = err.Error()
		if err := r.Status().Update(ctx, check); err != nil {
			return ctrl.Result{}, err
		}
	}
	return ctrl.Result{RequeueAfter: min(max(waited, shortestRetry), longestRetry)}, nil
}

// stopReturning runs when the cluster already has another version, which may be the result of a commit that was not recorded.
func (r *Releases) stopReturning(ctx context.Context, policy *v1alpha1.ReleasePolicy, check *v1alpha1.ReleaseCheck, now time.Time) error {
	if check == nil || !check.Returning() {
		return nil
	}
	commit := ""
	if policy.Spec.Rollback != nil {
		found, err := r.Git.Find(ctx, policy.Spec.Rollback.File, identifierOf(check))
		if err != nil {
			log.FromContext(ctx).Info("the commit of the return was not searched", "check", check.Name, "reason", err.Error())
		}
		commit = found
	}
	return r.finishReturn(ctx, check, commit, "Another version arrived first.", now)
}

func (r *Releases) finishReturn(ctx context.Context, check *v1alpha1.ReleaseCheck, commit, problem string, now time.Time) error {
	rollback := check.Status.Rollback
	rollback.FinishedAt = optionalTime(now)
	rollback.Commit, rollback.Problem = commit, problem
	decision := verdict.Decision{Verdict: verdict.Rejected, Reason: verdict.Reason(check.Status.Reason), Message: check.Status.Message}
	if commit != "" {
		decision.Verdict, rollback.Problem = verdict.RolledBack, ""
	}
	return r.record(ctx, check, decision, now)
}

func identifierOf(check *v1alpha1.ReleaseCheck) string { return check.Namespace + "/" + check.Name }
