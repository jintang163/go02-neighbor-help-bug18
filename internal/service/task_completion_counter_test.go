package service_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"go02-neighbor-help/internal/auth"
	"go02-neighbor-help/internal/model"
	"go02-neighbor-help/internal/service"
	"go02-neighbor-help/internal/store"
)

var errCompletionCounterWrite = errors.New("user counter write failed after task completion: profile store unavailable")

type failCompletionCounterStore struct {
	store.Store
	helperID string
}

func (s *failCompletionCounterStore) UpdateUser(ctx context.Context, user model.User) (model.User, error) {
	if user.ID == s.helperID && user.HelpCount > 0 {
		return model.User{}, errCompletionCounterWrite
	}
	return s.Store.UpdateUser(ctx, user)
}

func TestConfirmCompleteCounterWriteFailureKeepsCompletionRetryable(t *testing.T) {
	ctx, setupServices, mem := setup(t)
	requester := mustUser(t, ctx, setupServices, "counter_requester")
	helper := mustUser(t, ctx, setupServices, "counter_helper")
	post, err := setupServices.Post.Create(ctx, requester, model.PostInput{
		Type: model.PostRequest, Category: model.CategoryDelivery, Urgency: model.UrgencyNormal,
		Title: "履约计数失败恢复", Content: "完成任务时履约计数必须一起可靠保存", Publish: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	app, err := setupServices.Match.Apply(ctx, helper, post.ID, model.ApplyInput{})
	if err != nil {
		t.Fatal(err)
	}
	task, err := setupServices.Match.Accept(ctx, requester, app.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := setupServices.Task.ConfirmStart(ctx, requester, task.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := setupServices.Task.ConfirmStart(ctx, helper, task.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := setupServices.Task.MarkComplete(ctx, helper, task.ID); err != nil {
		t.Fatal(err)
	}

	failing := &failCompletionCounterStore{Store: mem, helperID: helper.ID}
	failingServices := service.NewServices(failing, auth.NewPasswordHasher(), auth.NewSessionManager(time.Hour), nil, 10)
	_, completionErr := failingServices.Task.ConfirmComplete(ctx, requester, task.ID)

	storedTask, taskErr := mem.GetTask(ctx, task.ID)
	storedPost, postErr := mem.GetPost(ctx, post.ID)
	storedRequester, requesterErr := mem.GetUserByID(ctx, requester.ID)
	storedHelper, helperErr := mem.GetUserByID(ctx, helper.ID)
	if taskErr != nil || postErr != nil || requesterErr != nil || helperErr != nil {
		t.Fatalf("read state after injected counter failure: task=%v post=%v requester=%v helper=%v", taskErr, postErr, requesterErr, helperErr)
	}

	if !errors.Is(completionErr, errCompletionCounterWrite) ||
		storedTask.Status != model.TaskPendingConfirm || storedPost.Status != model.PostPendingConfirm ||
		storedRequester.RequestCount != 0 || storedHelper.HelpCount != 0 {
		t.Fatalf("completion counter failure was swallowed or left terminal partial state: injected_error=%q operation_error=%v task=%s post=%s requester_count=%d helper_count=%d", errCompletionCounterWrite, completionErr, storedTask.Status, storedPost.Status, storedRequester.RequestCount, storedHelper.HelpCount)
	}
}
