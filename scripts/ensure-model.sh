#!/usr/bin/env sh
set -eu

echo "[boot] Starting standalone backend container"

MODEL_DIR="${MODEL_PATH:-/app/models/multilingual-e5-small}"
if [ "${MODEL_QUANTIZED:-true}" = "true" ]; then
  MODEL_FILE="$MODEL_DIR/onnx/model_quantized.onnx"
else
  MODEL_FILE="$MODEL_DIR/onnx/model.onnx"
fi
TOKENIZER_FILE="$MODEL_DIR/tokenizer.json"
AUTO_DOWNLOAD="${MODEL_AUTO_DOWNLOAD:-true}"

MODEL_VALID=false
if [ -f "$MODEL_FILE" ] && [ -f "$TOKENIZER_FILE" ]; then
  MODEL_SIZE=$(wc -c < "$MODEL_FILE")
  if [ "$MODEL_SIZE" -ge 1048576 ] &&
    ! head -c 4096 "$MODEL_FILE" | LC_ALL=C grep -Eiq '<!doctype[[:space:]]+html|<html|git-lfs.github.com/spec'; then
    MODEL_VALID=true
  fi
fi

if [ "$MODEL_VALID" = true ]; then
  echo "[model] ONNX model already present in $MODEL_DIR"
else
  echo "[model] ONNX model missing or invalid in $MODEL_DIR"

  if [ "$AUTO_DOWNLOAD" = "true" ]; then
    echo "[model] Downloading model files for deployment..."
    mkdir -p "$MODEL_DIR"
    /app/scripts/download-model.sh "$MODEL_DIR"
  else
    echo "[model] Auto-download disabled. Mount the models directory or enable MODEL_AUTO_DOWNLOAD=true."
    exit 1
  fi
fi

exec /app/ask-rules-server
