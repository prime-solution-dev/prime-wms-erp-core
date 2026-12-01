-- +goose Up
-- +goose StatementBegin
ALTER TABLE public.invoice_item
    ADD COLUMN IF NOT EXISTS batch_no character varying,
    ADD COLUMN IF NOT EXISTS serial_no character varying;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
ALTER TABLE public.invoice_item
    DROP COLUMN IF EXISTS serial_no,
    DROP COLUMN IF EXISTS batch_no;
-- +goose StatementEnd
