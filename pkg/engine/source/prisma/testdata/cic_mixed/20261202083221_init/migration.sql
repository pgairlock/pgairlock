-- CreateTable
CREATE TABLE "Ledger" (
    "id" SERIAL NOT NULL,
    "account" TEXT NOT NULL,
    "amount" INTEGER NOT NULL,

    CONSTRAINT "Ledger_pkey" PRIMARY KEY ("id")
);
