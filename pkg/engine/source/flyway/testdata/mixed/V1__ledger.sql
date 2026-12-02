-- a table and its index in one script

CREATE TABLE ledger (id int, account int);

/* Flyway classifies this one as non-transactional */
CREATE INDEX CONCURRENTLY
    ledger_account_idx ON ledger (account);
