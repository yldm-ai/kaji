package client

import (
	"context"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// ListTasks lists the task records of all hosts that the daemon knows.
func (c *Client) ListTasks(ctx context.Context, req protocol.TaskListRequest) (protocol.TaskListResponse, error) {
	var out protocol.TaskListResponse
	err := c.Call(ctx, protocol.MsgTaskListReq, req, &out)
	return out, err
}

// GetTask reads one task record with its history, by its ID or the beginning of it, its key or its session.
func (c *Client) GetTask(ctx context.Context, id string) (protocol.TaskRecord, error) {
	var out protocol.TaskRecord
	err := c.Call(ctx, protocol.MsgTaskGetReq, protocol.TaskGetRequest{ID: id}, &out)
	return out, err
}

// ArchiveTask puts away the record of a task that ended without a session.
func (c *Client) ArchiveTask(ctx context.Context, id string) (protocol.TaskRecord, error) {
	var out protocol.TaskRecord
	err := c.Call(ctx, protocol.MsgTaskArchiveReq, protocol.TaskArchiveRequest{ID: id}, &out)
	return out, err
}

// TaskBoard reads the task board. The daemon then sends task.changed after each change of it.
func (c *Client) TaskBoard(ctx context.Context, req protocol.TaskBoardRequest) (protocol.TaskBoard, error) {
	var out protocol.TaskBoard
	err := c.Call(ctx, protocol.MsgTaskBoardReq, req, &out)
	return out, err
}

// ExportTasks reads the whole task board in the stable format of protocol.TaskExport.
func (c *Client) ExportTasks(ctx context.Context) (protocol.TaskExport, error) {
	var out protocol.TaskExport
	err := c.Call(ctx, protocol.MsgTaskExportReq, protocol.TaskExportRequest{}, &out)
	return out, err
}

// CreateTask puts a task on the board that no session works on yet.
func (c *Client) CreateTask(ctx context.Context, req protocol.TaskCreateRequest) (protocol.TaskRecord, error) {
	var out protocol.TaskRecord
	err := c.Call(ctx, protocol.MsgTaskCreateReq, req, &out)
	return out, err
}

// UpdateTask edits or moves a task of the board.
func (c *Client) UpdateTask(ctx context.Context, req protocol.TaskUpdateRequest) (protocol.TaskRecord, error) {
	var out protocol.TaskRecord
	err := c.Call(ctx, protocol.MsgTaskUpdateReq, req, &out)
	return out, err
}

// LinkTask has a session that exists work on a task of the board.
func (c *Client) LinkTask(ctx context.Context, req protocol.TaskLinkRequest) (protocol.TaskRecord, error) {
	var out protocol.TaskRecord
	err := c.Call(ctx, protocol.MsgTaskLinkReq, req, &out)
	return out, err
}

// StartTaskAgain makes a task that ended ready for another session and returns the task to start, which has another ID when the old one is on another host.
func (c *Client) StartTaskAgain(ctx context.Context, req protocol.TaskAgainRequest) (protocol.TaskRecord, error) {
	var out protocol.TaskRecord
	err := c.Call(ctx, protocol.MsgTaskAgainReq, req, &out)
	return out, err
}

// AcceptTask records the outcome of an acceptance check.
func (c *Client) AcceptTask(ctx context.Context, req protocol.TaskAcceptRequest) (protocol.TaskRecord, error) {
	var out protocol.TaskRecord
	err := c.Call(ctx, protocol.MsgTaskAcceptReq, req, &out)
	return out, err
}
