import { inferTransactional, migrationName } from "./sqlfile";

describe("transactional flag inferred from the file", () => {
  it("is transactional by default", () => {
    expect(inferTransactional("ALTER TABLE orders ADD COLUMN note text;\n")).toBe(true);
  });

  it.each([
    "-- pgairlock:no-transaction\nCREATE INDEX CONCURRENTLY i ON t (c);",
    "  --  pgairlock:no-transaction  \nCREATE INDEX CONCURRENTLY i ON t (c);",
    "-- comment\n-- pgairlock:no-transaction\nCREATE INDEX CONCURRENTLY i ON t (c);",
  ])("is not transactional with the directive on its own line (%#)", (sql) => {
    expect(inferTransactional(sql)).toBe(false);
  });

  it("ignores the directive inside other text (negative)", () => {
    expect(inferTransactional("SELECT '-- pgairlock:no-transaction';")).toBe(true);
    expect(inferTransactional("-- pgairlock:no-transaction-please\nSELECT 1;")).toBe(true);
  });
});

describe("migration file names", () => {
  it("keeps a picked file's name and defaults otherwise", () => {
    expect(migrationName("V", "V7__add_note.sql")).toBe("V7__add_note.sql");
    expect(migrationName("V", "")).toBe("V1__change.sql");
    expect(migrationName("U", "  ")).toBe("U1__change.sql");
  });
});
