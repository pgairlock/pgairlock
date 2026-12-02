-- AlterTable
ALTER TABLE "Ledger" ADD COLUMN     "memo" TEXT;

-- CreateIndex
CREATE INDEX CONCURRENTLY "Ledger_account_idx" ON "Ledger"("account");
