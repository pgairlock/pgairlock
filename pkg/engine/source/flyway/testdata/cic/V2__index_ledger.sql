-- index without blocking writes
CREATE INDEX CONCURRENTLY ledger_account_idx ON ledger (account);
