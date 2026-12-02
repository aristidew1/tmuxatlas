--
-- PostgreSQL database cluster dump
--

\restrict MHwIIp1Jx0Zpgxq2t4LRbK5MiUwF0seSKVbTyS1kprIPxv6GxcdHQZBXH1L8F19

SET default_transaction_read_only = off;

SET client_encoding = 'UTF8';
SET standard_conforming_strings = on;

--
-- Drop databases (except postgres and template1)
--

DROP DATABASE IF EXISTS appdb;




--
-- Drop roles
--

DROP ROLE IF EXISTS app;
DROP ROLE IF EXISTS lecteur;


--
-- Roles
--

CREATE ROLE app;
ALTER ROLE app WITH SUPERUSER INHERIT CREATEROLE CREATEDB LOGIN REPLICATION BYPASSRLS PASSWORD 'SCRAM-SHA-256$4096:fixture$fixture:fixture';
CREATE ROLE lecteur;
ALTER ROLE lecteur WITH NOSUPERUSER INHERIT NOCREATEROLE NOCREATEDB NOLOGIN NOREPLICATION NOBYPASSRLS;

--
-- User Configurations
--








\unrestrict MHwIIp1Jx0Zpgxq2t4LRbK5MiUwF0seSKVbTyS1kprIPxv6GxcdHQZBXH1L8F19

--
-- Databases
--

--
-- Database "template1" dump
--

--
-- PostgreSQL database dump
--

\restrict sJYhZaFgEG0hKBsAeTJqWMjXgs06M1MwUnFkkAkJX7HNvdj7EiYsW8sKLX2PAK1

-- Dumped from database version 17.12
-- Dumped by pg_dump version 17.12

SET statement_timeout = 0;
SET lock_timeout = 0;
SET idle_in_transaction_session_timeout = 0;
SET transaction_timeout = 0;
SET client_encoding = 'UTF8';
SET standard_conforming_strings = on;
SELECT pg_catalog.set_config('search_path', '', false);
SET check_function_bodies = false;
SET xmloption = content;
SET client_min_messages = warning;
SET row_security = off;

UPDATE pg_catalog.pg_database SET datistemplate = false WHERE datname = 'template1';
DROP DATABASE template1;
--
-- Name: template1; Type: DATABASE; Schema: -; Owner: app
--

CREATE DATABASE template1 WITH TEMPLATE = template0 ENCODING = 'UTF8' LOCALE_PROVIDER = libc LOCALE = 'en_US.utf8';


ALTER DATABASE template1 OWNER TO app;

\unrestrict sJYhZaFgEG0hKBsAeTJqWMjXgs06M1MwUnFkkAkJX7HNvdj7EiYsW8sKLX2PAK1
\connect template1
\restrict sJYhZaFgEG0hKBsAeTJqWMjXgs06M1MwUnFkkAkJX7HNvdj7EiYsW8sKLX2PAK1

SET statement_timeout = 0;
SET lock_timeout = 0;
SET idle_in_transaction_session_timeout = 0;
SET transaction_timeout = 0;
SET client_encoding = 'UTF8';
SET standard_conforming_strings = on;
SELECT pg_catalog.set_config('search_path', '', false);
SET check_function_bodies = false;
SET xmloption = content;
SET client_min_messages = warning;
SET row_security = off;

--
-- Name: DATABASE template1; Type: COMMENT; Schema: -; Owner: app
--

COMMENT ON DATABASE template1 IS 'default template for new databases';


--
-- Name: template1; Type: DATABASE PROPERTIES; Schema: -; Owner: app
--

ALTER DATABASE template1 IS_TEMPLATE = true;


\unrestrict sJYhZaFgEG0hKBsAeTJqWMjXgs06M1MwUnFkkAkJX7HNvdj7EiYsW8sKLX2PAK1
\connect template1
\restrict sJYhZaFgEG0hKBsAeTJqWMjXgs06M1MwUnFkkAkJX7HNvdj7EiYsW8sKLX2PAK1

SET statement_timeout = 0;
SET lock_timeout = 0;
SET idle_in_transaction_session_timeout = 0;
SET transaction_timeout = 0;
SET client_encoding = 'UTF8';
SET standard_conforming_strings = on;
SELECT pg_catalog.set_config('search_path', '', false);
SET check_function_bodies = false;
SET xmloption = content;
SET client_min_messages = warning;
SET row_security = off;

--
-- Name: DATABASE template1; Type: ACL; Schema: -; Owner: app
--

REVOKE CONNECT,TEMPORARY ON DATABASE template1 FROM PUBLIC;
GRANT CONNECT ON DATABASE template1 TO PUBLIC;


--
-- PostgreSQL database dump complete
--

\unrestrict sJYhZaFgEG0hKBsAeTJqWMjXgs06M1MwUnFkkAkJX7HNvdj7EiYsW8sKLX2PAK1

--
-- Database "appdb" dump
--

--
-- PostgreSQL database dump
--

\restrict brJzJBJUBwb9GJjZTTDxqMYeaI4XfklEcoJPzY96jBUhb7HEw2wynjawxdh9Lt5

-- Dumped from database version 17.12
-- Dumped by pg_dump version 17.12

SET statement_timeout = 0;
SET lock_timeout = 0;
SET idle_in_transaction_session_timeout = 0;
SET transaction_timeout = 0;
SET client_encoding = 'UTF8';
SET standard_conforming_strings = on;
SELECT pg_catalog.set_config('search_path', '', false);
SET check_function_bodies = false;
SET xmloption = content;
SET client_min_messages = warning;
SET row_security = off;

--
-- Name: appdb; Type: DATABASE; Schema: -; Owner: app
--

CREATE DATABASE appdb WITH TEMPLATE = template0 ENCODING = 'UTF8' LOCALE_PROVIDER = libc LOCALE = 'en_US.utf8';


ALTER DATABASE appdb OWNER TO app;

\unrestrict brJzJBJUBwb9GJjZTTDxqMYeaI4XfklEcoJPzY96jBUhb7HEw2wynjawxdh9Lt5
\connect appdb
\restrict brJzJBJUBwb9GJjZTTDxqMYeaI4XfklEcoJPzY96jBUhb7HEw2wynjawxdh9Lt5

SET statement_timeout = 0;
SET lock_timeout = 0;
SET idle_in_transaction_session_timeout = 0;
SET transaction_timeout = 0;
SET client_encoding = 'UTF8';
SET standard_conforming_strings = on;
SELECT pg_catalog.set_config('search_path', '', false);
SET check_function_bodies = false;
SET xmloption = content;
SET client_min_messages = warning;
SET row_security = off;

SET default_tablespace = '';

SET default_table_access_method = heap;

--
-- Name: notes; Type: TABLE; Schema: public; Owner: app
--

CREATE TABLE public.notes (
    n text
);


ALTER TABLE public.notes OWNER TO app;

--
-- Name: t; Type: TABLE; Schema: public; Owner: app
--

CREATE TABLE public.t (
    v integer
);


ALTER TABLE public.t OWNER TO app;

--
-- Data for Name: notes; Type: TABLE DATA; Schema: public; Owner: app
--

COPY public.notes (n) FROM stdin;
CREATE ROLE app;
DROP ROLE IF EXISTS app;
\.


--
-- Data for Name: t; Type: TABLE DATA; Schema: public; Owner: app
--

COPY public.t (v) FROM stdin;
2
\.


--
-- PostgreSQL database dump complete
--

\unrestrict brJzJBJUBwb9GJjZTTDxqMYeaI4XfklEcoJPzY96jBUhb7HEw2wynjawxdh9Lt5

--
-- Database "postgres" dump
--

--
-- PostgreSQL database dump
--

\restrict sBlbuFZGpJXtgleLnsLPt81gbB9tNuH4ZbjxtdcahoRwjVlD2qIohZUAglifaad

-- Dumped from database version 17.12
-- Dumped by pg_dump version 17.12

SET statement_timeout = 0;
SET lock_timeout = 0;
SET idle_in_transaction_session_timeout = 0;
SET transaction_timeout = 0;
SET client_encoding = 'UTF8';
SET standard_conforming_strings = on;
SELECT pg_catalog.set_config('search_path', '', false);
SET check_function_bodies = false;
SET xmloption = content;
SET client_min_messages = warning;
SET row_security = off;

DROP DATABASE postgres;
--
-- Name: postgres; Type: DATABASE; Schema: -; Owner: app
--

CREATE DATABASE postgres WITH TEMPLATE = template0 ENCODING = 'UTF8' LOCALE_PROVIDER = libc LOCALE = 'en_US.utf8';


ALTER DATABASE postgres OWNER TO app;

\unrestrict sBlbuFZGpJXtgleLnsLPt81gbB9tNuH4ZbjxtdcahoRwjVlD2qIohZUAglifaad
\connect postgres
\restrict sBlbuFZGpJXtgleLnsLPt81gbB9tNuH4ZbjxtdcahoRwjVlD2qIohZUAglifaad

SET statement_timeout = 0;
SET lock_timeout = 0;
SET idle_in_transaction_session_timeout = 0;
SET transaction_timeout = 0;
SET client_encoding = 'UTF8';
SET standard_conforming_strings = on;
SELECT pg_catalog.set_config('search_path', '', false);
SET check_function_bodies = false;
SET xmloption = content;
SET client_min_messages = warning;
SET row_security = off;

--
-- Name: DATABASE postgres; Type: COMMENT; Schema: -; Owner: app
--

COMMENT ON DATABASE postgres IS 'default administrative connection database';


--
-- PostgreSQL database dump complete
--

\unrestrict sBlbuFZGpJXtgleLnsLPt81gbB9tNuH4ZbjxtdcahoRwjVlD2qIohZUAglifaad

--
-- PostgreSQL database cluster dump complete
--

