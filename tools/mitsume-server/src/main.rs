//! mitsume-server runs a model of Mitsume (https://github.com/sizumita/mitsume-engine) with the API of
//! dictionary/convserver of goda-skk.vim, on the local machine only:
//!
//!     mitsume-server [--port PORT] [--threads THREADS] MODEL_DIRECTORY
//!
//!     POST /api/kanji/convert {"hiragana", "context", "num_candidates"}
//!                             -> {"candidates", "candidate_tokens": [{"text", "score"}]}
//!     POST /api/kanji/rank    {"hiragana", "context", "candidates"} -> {"scores"}
//!     POST /api/kanji/readings {"text", "readings", "context", "after"} -> {"scores"}
//!     GET  /health            200 once the model is read

use mitsume_core::lm_plan::ThreeTierConfig;
use mitsume_ggml::{DeviceMode, GgmlRuntime, QuantMode, RuntimeOptions};
use serde_json::{json, Value};
use std::{collections::HashMap, io::Read, path::Path, process::exit};
use tiny_http::{Header, Method, Request, Response, Server};

/// The reverse model, four times as slow, is asked only when the forward one gives the second candidate a score this
/// near to that of the first: 1 word in 3, with the same candidates first as when always asked.
const REVERSE_GAP: f32 = 3.0;
/// How many candidates the reverse model reads, as in the conversion of Mitsume.
const FINALISTS: usize = 5;
/// The longest reading and context, in characters, and the most candidates.
const MAX_READING: usize = 100;
const MAX_CONTEXT: usize = 120;
const MAX_CANDIDATES: usize = 200;
/// How many conversions of a reading tell how likely it is.
const CONVERSIONS: usize = 3;
const MAX_BODY: u64 = 1 << 20;

type Reply = Result<Value, (u16, String)>;

fn usage() -> ! {
    eprintln!("usage: mitsume-server [--port PORT] [--threads THREADS] MODEL_DIRECTORY");
    exit(2)
}

fn fail(what: &str, e: impl std::fmt::Display) -> ! {
    eprintln!("mitsume-server: {what}: {e}");
    exit(1)
}

fn main() {
    let (mut port, mut threads, mut dir) = (3100u16, 0i32, None);
    let mut args = std::env::args().skip(1);
    while let Some(a) = args.next() {
        let mut number = || args.next().unwrap_or_else(|| usage());
        match a.as_str() {
            "--port" => port = number().parse().unwrap_or_else(|_| usage()),
            "--threads" => threads = number().parse().unwrap_or_else(|_| usage()),
            _ if a.starts_with('-') || dir.is_some() => usage(),
            _ => dir = Some(a),
        }
    }
    let dir = dir.unwrap_or_else(|| usage());
    if threads <= 0 {
        // As one more than the CPUs free slows it down several times.
        let cpus = std::thread::available_parallelism().map_or(1, |n| n.get() as i32);
        threads = if cpus > 4 { 4 } else { (cpus - 1).max(1) };
    }
    // The port first: one in use is told before the model is read. The requests wait for it.
    let server = Server::http(("127.0.0.1", port)).unwrap_or_else(|e| fail(&format!("port {port}"), e));
    let opts = RuntimeOptions {
        device: DeviceMode::Cpu,
        // As right as the 16 bits of the file, in less than half the time.
        lm_quant: QuantMode::Q8_0,
        n_threads: threads,
        ..RuntimeOptions::default()
    };
    let mut rt = GgmlRuntime::open(Path::new(&dir), opts).unwrap_or_else(|e| fail(&dir, e));
    eprintln!("mitsume-server: {} on http://127.0.0.1:{port}, {threads} threads", rt.backend_summary());
    for mut request in server.incoming_requests() {
        let (code, body) = match answer(&mut rt, &mut request) {
            Ok(v) => (200, v),
            Err((code, e)) => (code, json!({ "error": e })),
        };
        let json = Header::from_bytes("Content-Type", "application/json").unwrap();
        // The client may be gone.
        let _ = request.respond(Response::from_string(body.to_string()).with_status_code(code).with_header(json));
    }
}

fn answer(rt: &mut GgmlRuntime, request: &mut Request) -> Reply {
    // A web page asks with an Origin: none may.
    if request.headers().iter().any(|h| h.field.equiv("Origin")) {
        return Err((403, "not for web pages".into()));
    }
    let run = match (request.method(), request.url()) {
        (Method::Get, "/health") => return Ok(json!({ "status": "ok" })),
        (Method::Post, "/api/kanji/convert") => convert,
        (Method::Post, "/api/kanji/rank") => rank,
        (Method::Post, "/api/kanji/readings") => readings,
        _ => return Err((404, "no such request".into())),
    };
    let mut body = String::new();
    request.as_reader().take(MAX_BODY).read_to_string(&mut body).map_err(|e| (400, e.to_string()))?;
    let q: Value = serde_json::from_str(&body).map_err(|e| (400, e.to_string()))?;
    let context = q["context"].as_str().unwrap_or("");
    let skip = context.chars().count().saturating_sub(MAX_CONTEXT);
    let context: String = context.chars().skip(skip).collect();
    run(rt, &q, &context)
}

/// The field name of q, a reading or a text.
fn field<'a>(q: &'a Value, name: &str) -> Result<&'a str, (u16, String)> {
    let s = q[name].as_str().ok_or((400, format!("no {name}")))?;
    if s.chars().count() > MAX_READING {
        return Err((400, format!("{name} is too long")));
    }
    Ok(s)
}

/// The field name of q, a list of strings that are not empty.
fn list<'a>(q: &'a Value, name: &str) -> Result<Vec<&'a str>, (u16, String)> {
    let all = q[name].as_array().ok_or((400, format!("no {name}")))?;
    let texts: Vec<&str> = all.iter().filter_map(|c| c.as_str().filter(|c| !c.is_empty())).collect();
    if texts.len() != all.len() || texts.len() > MAX_CANDIDATES {
        return Err((400, format!("{name} that are empty, no strings or too many")));
    }
    Ok(texts)
}

fn convert(rt: &mut GgmlRuntime, q: &Value, context: &str) -> Reply {
    let reading = field(q, "hiragana")?;
    if reading.is_empty() {
        return Ok(json!({ "candidates": [] }));
    }
    let count = q["num_candidates"].as_u64().unwrap_or(5).clamp(1, 20) as usize;
    let (cs, _) = rt.convert(context, reading, count).map_err(|e| (500, e))?;
    let texts: Vec<&str> = cs.iter().take(count).map(|c| c.text.as_str()).collect();
    let tokens: Vec<Value> = cs.iter().take(count).map(|c| json!({ "text": c.text, "score": c.score })).collect();
    Ok(json!({ "candidates": texts, "candidate_tokens": tokens }))
}

fn rank(rt: &mut GgmlRuntime, q: &Value, context: &str) -> Reply {
    let reading = field(q, "hiragana")?;
    let texts = list(q, "candidates")?;
    // A character that the model does not know has no score that says anything.
    let unknown = rt.engine.vocab().id('\u{ffff}');
    let known: Vec<bool> = texts.iter().map(|t| rt.engine.vocab().encode(t).all(|id| id != unknown)).collect();
    let few: Vec<&str> = texts.iter().zip(&known).filter(|(_, &k)| k).map(|(t, _)| *t).collect();
    let mut scores = scores(rt, context, reading, &few).map_err(|e| (500, e))?.into_iter();
    let scores: Vec<Option<f32>> = known.iter().map(|&k| if k { scores.next() } else { None }).collect();
    Ok(json!({ "scores": scores }))
}

/// The scores of texts, conversions of reading, after context: those of the forward model, or, when it is not sure,
/// of the three models, with their weights in the conversion of Mitsume.
fn scores(rt: &mut GgmlRuntime, context: &str, reading: &str, texts: &[&str]) -> Result<Vec<f32>, String> {
    if texts.is_empty() {
        return Ok(vec![]);
    }
    let forward: Vec<f32> = rt.score_texts(context, texts, false)?.iter().map(|s| s[0]).collect();
    let mut sorted = forward.clone();
    sorted.sort_by(|a, b| b.total_cmp(a));
    if sorted.len() < 2 || sorted[0] - sorted[1] >= REVERSE_GAP {
        return Ok(forward);
    }
    let default = ThreeTierConfig::default();
    let rw = rt.opts.rw.unwrap_or(default.rw);
    let rc = rt.opts.rc.unwrap_or(default.rc);
    let pw = rt.opts.exact_pruner_weight.or(rt.opts.pruner_weight).unwrap_or(default.pruner_weight);

    // A word that the pruner does not have is a little worse than its worst.
    let known = pruner(rt, context, reading)?;
    let missing = known.values().copied().fold(0.0, f32::min) - 3.0;
    let mut fused: Vec<f32> =
        texts.iter().zip(&forward).map(|(t, f)| f + pw * known.get(*t).copied().unwrap_or(missing)).collect();

    let mut order: Vec<usize> = (0..texts.len()).collect();
    order.sort_by(|&a, &b| fused[b].total_cmp(&fused[a]));
    let (best, rest) = order.split_at(order.len().min(FINALISTS));
    let finalists: Vec<&str> = best.iter().map(|&i| texts[i]).collect();
    for (&i, s) in best.iter().zip(rt.score_texts(context, &finalists, true)?) {
        fused[i] += rw * s[1] + rc * s[2];
    }
    // The others come after them, in their order.
    let last = best.iter().map(|&i| fused[i]).fold(f32::INFINITY, f32::min);
    if let Some(&first) = rest.first() {
        let shift = last - 5.0 - fused[first];
        for &i in rest {
            fused[i] += shift;
        }
    }
    Ok(fused)
}

/// Which reading text has between context and after, the reading of what comes next. The models know no readings, so
/// that a reading is as likely as, together,
/// - it is as a text in hiragana,
/// - the pruner has text for it,
/// - what it converts to is: 原稿 for げんこう, where 現行, the text, is wrong.
fn readings(rt: &mut GgmlRuntime, q: &Value, context: &str) -> Reply {
    let text = field(q, "text")?;
    let after = q["after"].as_str().unwrap_or("");
    let readings = list(q, "readings")?;
    let whole: Vec<String> = readings.iter().map(|r| format!("{r}{after}")).collect();
    if whole.iter().any(|w| w.chars().count() > MAX_READING) {
        return Err((400, "a reading is too long".into()));
    }
    let mut scores = vec![];
    for (reading, whole) in readings.iter().zip(&whole) {
        scores.push(score_reading(rt, context, text, reading, whole).map_err(|e| (500, e))?);
    }
    Ok(json!({ "scores": scores }))
}

fn score_reading(rt: &mut GgmlRuntime, context: &str, text: &str, reading: &str, whole: &str) -> Result<f32, String> {
    /// The least that the pruner says of text: it does not have all the words.
    const UNKNOWN: f32 = -12.0;
    let known = pruner(rt, context, reading)?.get(text).copied().unwrap_or(UNKNOWN).max(UNKNOWN);
    // The forward model alone is enough to find them.
    let gate = rt.opts.rev_gate.replace(0.0);
    let converted = rt.convert(context, whole, CONVERSIONS);
    rt.opts.rev_gate = gate;
    let (conversions, _) = converted?;
    // The reading itself first.
    let texts: Vec<&str> = std::iter::once(whole).chain(conversions.iter().map(|c| c.text.as_str())).collect();
    let scores: Vec<f32> = rt.score_texts(context, &texts, false)?.iter().map(|s| s[0]).collect();
    let best = scores[1..].iter().copied().fold(f32::NEG_INFINITY, f32::max);
    // The logarithm of the sum of their probabilities.
    let sum = if best.is_finite() { best + scores[1..].iter().map(|s| (s - best).exp()).sum::<f32>().ln() } else { scores[0] };
    Ok(scores[0] + known + sum)
}

/// The scores that the pruner, which knows the reading, gives to the words of all of it.
fn pruner(rt: &mut GgmlRuntime, context: &str, reading: &str) -> Result<HashMap<String, f32>, String> {
    let mut known = HashMap::new();
    let mut conversion = rt.engine.open(context, reading, 1).map_err(|e| e.to_string())?;
    if conversion.segments().is_empty() && conversion.split(0).is_err() {
        return Ok(known);
    }
    if let Some(last) = conversion.segments().len().checked_sub(1) {
        for c in rt.engine.span_candidates(&mut conversion, 0, last, 0).map_err(|e| e.to_string())? {
            if !c.partial && !c.path.is_empty() {
                known.entry(c.text).or_insert(c.score);
            }
        }
    }
    Ok(known)
}
