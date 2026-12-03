struct CullGroupGPU {
    uint start;
    uint count;
    uint block_start;
    uint block_count;
    uint out_base;
    uint pad0;
    uint pad1;
    uint pad2;
};

struct CullBlockMeta {
    uint group_idx;
    uint local_block_idx;
};

struct DrawIndirectCommand {
    uint vertex_count;
    uint instance_count;
    uint first_vertex;
    uint first_instance;
};
