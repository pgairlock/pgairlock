-- +goose Up
ALTER TABLE server_state ADD COLUMN engine_inputs_sha text;
