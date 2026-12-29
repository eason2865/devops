ALTER TABLE project
    ADD COLUMN settings_version bigint NOT NULL DEFAULT 1 CHECK (settings_version > 0),
    ADD COLUMN builds_paused boolean NOT NULL DEFAULT false;

UPDATE policy_role SET permissions=array_append(permissions, 'project.manage'), version=version+1
WHERE code='maintainer' AND builtin;
