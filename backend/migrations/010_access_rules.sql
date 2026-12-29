CREATE TABLE access_rule (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 method text NOT NULL CHECK(method IN ('*','GET','POST','PATCH','DELETE')),
 pattern text NOT NULL CHECK(pattern LIKE '/openapi/%' AND length(pattern)<=240),
 effect text NOT NULL CHECK(effect IN ('allow','deny')),
 created_by bigint REFERENCES principal,
 created_at timestamptz NOT NULL DEFAULT now(),
 UNIQUE(method,pattern,effect)
);
INSERT INTO access_rule(method,pattern,effect) VALUES
 ('*','/openapi/projects/*/pipeline','allow'),
 ('GET','/openapi/me','allow'),
 ('GET','/openapi/projects','allow'),
 ('GET','/openapi/projects/*','allow'),
 ('GET','/openapi/projects/*/build_options','allow'),
 ('*','/openapi/projects/*/runs/**','allow'),
 ('GET','/openapi/projects/*/artifacts/*/download','allow'),
 ('*','/openapi/projects/*/checks','allow'),
 ('*','/openapi/projects/*/releases/**','allow'),
 ('*','/openapi/projects/*/deployments','allow'),
 ('GET','/openapi/projects/*/monitor','allow');
