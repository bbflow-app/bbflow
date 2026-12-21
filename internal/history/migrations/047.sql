-- search_rows has the rows. No view keeps the earlier name.
DROP VIEW terminal_rows;

-- A manifest of apiVersion 2 has the fields of a single tool of apiVersion 3.
UPDATE external_plugins SET manifest = json_set(manifest, '$.apiVersion', 3)
WHERE manifest->>'apiVersion' = 2;
