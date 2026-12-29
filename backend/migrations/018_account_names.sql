-- Update only untouched bootstrap accounts. Never replace a chosen display name.
UPDATE principal p SET display_name=seed.new_name
FROM (VALUES (1,'管理员','admin'),(2,'项目维护者','ops01'),
             (3,'开发者','dev01'),(4,'测试人员','qa01')) AS seed(id,old_name,new_name)
WHERE p.id=seed.id AND p.display_name=seed.old_name
  AND NOT EXISTS (SELECT 1 FROM principal other WHERE lower(other.display_name)=seed.new_name);
