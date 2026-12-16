# libnpf built as ycode embeds it (ycode's tests/fuzz/npf/CMakeLists.txt does the same): ycode's vendored copy has no
# Monocypher of its own, it takes the parent's "monocypher" target. e2e/run.sh: -DLIBNPF_SRC=... -DMONOCYPHER_SRC=...
cmake_minimum_required(VERSION 3.16)
project(ycode_platform_e2e_npf C)
add_library(monocypher STATIC ${MONOCYPHER_SRC}/monocypher.c ${MONOCYPHER_SRC}/monocypher-ed25519.c)
target_include_directories(monocypher PUBLIC ${MONOCYPHER_SRC})
set(NPF_BUILD_LIB OFF CACHE BOOL "" FORCE)
set(NPF_BUILD_TESTS OFF CACHE BOOL "" FORCE)
set(NPF_BUILD_EXAMPLES OFF CACHE BOOL "" FORCE)
set(NPF_PORTMAP OFF CACHE BOOL "" FORCE)
add_subdirectory(${LIBNPF_SRC} libnpf)
