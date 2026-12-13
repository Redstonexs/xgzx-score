import { Link } from "react-router-dom";
import { Box, Button, Card, Container, Flex, Heading, Text } from "@radix-ui/themes";
import { Compass } from "lucide-react";

export function NotFoundPage() {
  return (
    <Box style={{ minHeight: "100vh", display: "flex", alignItems: "center" }}>
      <Container size="1" px="4">
        <Card size="4" variant="surface">
          <Flex direction="column" align="center" gap="3" py="4" style={{ textAlign: "center" }}>
            <Compass size={40} color="var(--accent-9)" />
            <Heading size="6">页面不存在</Heading>
            <Text size="2" color="gray">
              请检查访问链接是否正确，或通过评委专属二维码重新进入。
            </Text>
            <Button asChild variant="soft" mt="2">
              <Link to="/">返回首页</Link>
            </Button>
          </Flex>
        </Card>
      </Container>
    </Box>
  );
}
