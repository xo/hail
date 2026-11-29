//! brushref prints what brush-parser makes of each input, so that the Go
//! port in hail can be compared with it.
//!
//! Usage: brushref <parse|tokens|word> < inputs
//!
//! The inputs are separated by the byte 0x1e. For each input it writes the
//! fields below, separated by 0x1f, and ends the record with 0x1e:
//!
//!   parse:  RON of ParseResult { input, result }, or "ERROR: <message>";
//!           then the Display text of the program (empty on error).
//!   tokens: RON of TokenizerResult { input, result }, or "ERROR: <message>".
//!   word:   RON of ParseTestResults { input, result }, or "ERROR: <message>".
use brush_parser::{Parser, ParserOptions};
use insta::_macro_support::{SerializationFormat, serialize_value};
use std::io::{Read, Write};

#[derive(serde::Serialize)]
struct ParseResult<'a, T> {
    input: &'a str,
    result: &'a T,
}

#[derive(serde::Serialize)]
struct TokenizerResult<'a, T> {
    input: &'a str,
    result: &'a T,
}

#[derive(serde::Serialize)]
struct ParseTestResults<'a, T> {
    input: &'a str,
    result: &'a T,
}

fn main() {
    let mode = std::env::args().nth(1).expect("mode");
    let mut all = String::new();
    std::io::stdin().read_to_string(&mut all).expect("stdin");
    let options = ParserOptions::default();
    let mut out = std::io::stdout().lock();
    for input in all.split('\u{1e}') {
        if input.is_empty() {
            continue;
        }
        let record = match mode.as_str() {
            "parse" => {
                let mut parser = Parser::new(input.as_bytes(), &options);
                match parser.parse_program() {
                    Ok(p) => format!(
                        "{}\u{1f}{}",
                        serialize_value(&ParseResult { input, result: &p }, SerializationFormat::Ron),
                        p
                    ),
                    Err(e) => format!("ERROR: {e}\u{1f}"),
                }
            }
            "tokens" => match brush_parser::uncached_tokenize_str(input, &options.tokenizer_options()) {
                Ok(t) => serialize_value(&TokenizerResult { input, result: &t }, SerializationFormat::Ron),
                Err(e) => format!("ERROR: {e}"),
            },
            "word" => match brush_parser::word::parse(input, &options) {
                Ok(w) => serialize_value(&ParseTestResults { input, result: &w }, SerializationFormat::Ron),
                Err(e) => format!("ERROR: {e}"),
            },
            _ => panic!("unknown mode {mode}"),
        };
        out.write_all(record.as_bytes()).unwrap();
        out.write_all("\u{1e}".as_bytes()).unwrap();
    }
}
