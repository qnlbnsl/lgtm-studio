UPDATE projects SET import_extras = json_remove(import_extras, '$.agents')
WHERE import_extras <> '' AND import_extras LIKE '%"agents"%';
